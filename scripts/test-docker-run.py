#!/usr/bin/env python3
"""Black-box test for a locally built scheduler. Requires Python 3.9+ and Docker.

docker build --target scheduler -t gocron-run:verify .
python scripts/test-docker-run.py [--image TAG] [--db mysql57|mysql84|postgres]

No host ports, bind mounts, Compose, existing database, login or CAPTCHA solving.
"""

import argparse
import base64
from contextlib import ExitStack
import io
import json
import re
import secrets
import subprocess
import tarfile
import time
from urllib.parse import urlencode


IMAGES = {'mysql57': 'mysql:5.7', 'mysql84': 'mysql:8.4', 'postgres': 'postgres:16-alpine'}
BASE = 'http://127.0.0.1:5920'
STATUS = '/api/install/status'
KEYS = {'identity/client/key.pem', 'identity/bundle/ca.key'}
CERTS = {'identity/client/ca.pem', 'identity/client/cert.pem',
         'identity/bundle/ca.pem', 'identity/bundle/client-ca.pem'}


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def docker(*args, data=b'', timeout=120):
    # Do not include commands, responses, config contents or raw logs in errors.
    try:
        result = subprocess.run(['docker', *args], input=data, capture_output=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        raise RuntimeError(f'docker {args[0]} timed out') from None
    require(result.returncode == 0, f'docker {args[0]} failed ({result.returncode})')
    return result.stdout + (result.stderr if args[0] == 'logs' else b'')


def create(stack, *options):
    cid = docker('create', *options, timeout=300).decode().strip()
    stack.callback(docker, 'rm', '-fv', cid)  # also remove anonymous DB data volume
    docker('start', cid)
    return cid


def database(stack, network, mode, password):
    pg = mode == 'postgres'
    if pg:
        env = ['POSTGRES_DB=fixture', 'POSTGRES_USER=fixture', 'POSTGRES_PASSWORD=' + password]
        client = 'PGPASSWORD="$POSTGRES_PASSWORD" psql -h 127.0.0.1 -U fixture -d fixture -Atq -F "\t" -v ON_ERROR_STOP=1'
    else:
        env = ['MYSQL_DATABASE=fixture', 'MYSQL_USER=fixture', 'MYSQL_PASSWORD=' + password,
               'MYSQL_ROOT_PASSWORD=' + secrets.token_hex(24)]
        client = 'MYSQL_PWD="$MYSQL_PASSWORD" mysql -h 127.0.0.1 -u fixture -D fixture -sN'
    db = create(stack, '--network', network, '--network-alias', 'db',
                *(arg for pair in env for arg in ('-e', pair)), IMAGES[mode])

    def sql(query):
        return docker('exec', '-i', db, 'sh', '-ec', client, data=query.encode()).decode().strip()

    # Require TCP: the images' temporary initialization servers use Unix sockets.
    docker('exec', db, 'sh', '-ec', f'until echo "SELECT 1" | {client} >/dev/null 2>&1; do sleep 1; done')
    if pg:
        version = sql('SHOW server_version;')
    else:
        version = sql('SELECT VERSION(), @@character_set_server, @@character_set_database;')
        if mode == 'mysql57':
            require(version.split() == ['5.7.44', 'latin1', 'latin1'], 'Expected stock MySQL 5.7.44 latin1')
        else:
            require(version.startswith('8.4.'), 'Expected MySQL 8.4')
    print('Fresh database:', mode, version, flush=True)
    return sql


def fetch(app, path, form=None):
    if form is None:
        return docker('exec', app, 'wget', '-qO-', '-T', '10', BASE + path)
    return docker('exec', '-i', app, 'sh', '-ec', 'wget -qO- -T 60 --post-data="$(cat)" "$1"',
                  'sh', BASE + path, data=urlencode(form).encode())


def api(app, path, form=None):
    response = json.loads(fetch(app, path, form))
    require(response.get('code') == 0, f'API failed: {path}')
    return response.get('data')


def status(app, installed):
    docker('exec', app, 'sh', '-ec', 'until wget -T 2 -qO /dev/null "$1"; do sleep 1; done',
           'sh', BASE + STATUS, timeout=45)
    require(api(app, STATUS) is installed, f'Expected installed={installed}')


def web(app):
    html = fetch(app, '/').decode()
    assets = re.findall(r'(?:href|src)="(/public/static/[\w.-]+\.(?:js|css))"', html)
    require('<div id="app"' in html and {p.rsplit('.', 1)[1] for p in assets} == {'js', 'css'},
            'Missing Vue root or entry assets')
    for path in set(assets):
        body = fetch(app, path)
        require(body and b'<!doctype html' not in body.lower(), 'Missing Vue asset: ' + path)
    require(b'github.com/ouqiang/gocron' in fetch(app, '/public/NOTICE.txt'), 'Missing NOTICE')


def files(app, directory):
    # Docker cp works on stopped containers too. Never unpack credentials onto disk.
    archive = docker('cp', app + ':/app/' + directory + '/.', '-')
    with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
        for item in tar:
            require(item.isdir() or item.isfile(), 'Unexpected link or special file')
            yield item.name.removeprefix('./').rstrip('/'), item, (tar.extractfile(item).read() if item.isfile() else None)


def snapshot(app, uid):
    state = {}
    for path, item, body in files(app, 'conf'):
        if path in ('install.lock', '.version'):
            require(item.isfile() and (body or path == 'install.lock'), 'Invalid installation markers')
        elif path == 'app.ini' or path == 'identity' or path.startswith('identity/'):
            require(item.uid == uid and item.mode == (0o700 if item.isdir() else 0o600),
                    'Incorrect owner or permissions: ' + path)
        else:
            continue
        state[path] = body
    require({'install.lock', '.version', 'app.ini', 'identity'} | KEYS | CERTS <= state.keys(),
            'Missing installation files or identity')
    return state


def check_logs(app, forbidden):
    def inspect(body):
        require(not any(secret in body for secret in forbidden), 'Scheduler log contains secret material')
    inspect(docker('logs', app))
    for _, _, body in files(app, 'log'):
        if body:
            inspect(body)


def check_install(app, sql):
    status(app, True)
    require(sql("SELECT COUNT(*) FROM dr_user WHERE name='fixtureadmin' AND email='fixture@localhost.test' "
                "AND status=1 AND is_admin=1 AND password LIKE 'bcrypt-sha256:%';") == '1',
            'Expected an active admin with hashed password')
    challenge = api(app, '/api/user/captcha')
    image = challenge['image']
    require(challenge['id'] and challenge['expires_in'] > 0 and image.startswith('data:image/png;base64,')
            and base64.b64decode(image.split(',', 1)[1], validate=True).startswith(b'\x89PNG\r\n\x1a\n'),
            'Expected a PNG CAPTCHA with ID and expiry')


def check_schedule(sql):
    previous = int(sql('SELECT COALESCE(MAX(id),0) FROM dr_task_log;'))
    for _ in range(30):
        row = sql(f"SELECT id,result FROM dr_task_log WHERE id>{previous} AND name='http-probe' "
                  "AND protocol=1 AND status=2 ORDER BY id DESC LIMIT 1;")
        if row and re.search(r'"data"\s*:\s*true', row):
            print('Fresh scheduled HTTP installed=true, log id', int(row.split()[0]), flush=True)
            return
        time.sleep(1)
    raise RuntimeError('No new successful scheduled HTTP status response')


def run(stack, image, mode):
    image_id = docker('image', 'inspect', '--format', '{{.Id}}', image).decode().strip()
    name = 'gocron-test-' + secrets.token_hex(16)
    print('Isolated run:', name, image_id, flush=True)
    network = docker('network', 'create', '--internal', name).decode().strip()
    stack.callback(docker, 'network', 'rm', network)
    options = ['--network', network]
    for target in ('conf', 'log'):
        volume = docker('volume', 'create', name + '-' + target).decode().strip()
        stack.callback(docker, 'volume', 'rm', volume)
        options.extend(['-v', volume + ':/app/' + target])

    password, admin = secrets.token_hex(20), secrets.token_hex(20)
    sql = database(stack, network, mode, password)
    # Separate stack so rm/recreate destroys only the scheduler, not its volumes.
    scheduler = stack.enter_context(ExitStack())
    app = create(scheduler, *options, image_id)
    uid = int(docker('exec', app, 'id', '-u'))
    require(uid != 0, 'Scheduler must run as non-root')
    status(app, False)
    web(app)
    pg = mode == 'postgres'
    api(app, '/api/install/store', dict(db_type='postgres' if pg else 'mysql', db_host='db',
        db_port=5432 if pg else 3306, db_username='fixture', db_password=password, db_name='fixture',
        db_table_prefix='dr_', admin_username='fixtureadmin', admin_password=admin,
        confirm_admin_password=admin, admin_email='fixture@localhost.test'))
    check_install(app, sql)
    where = "table_schema='public'" if pg else "table_schema='fixture' AND table_collation LIKE 'utf8mb4%'"
    require(sql('SELECT COUNT(*) FROM information_schema.tables WHERE ' + where + ';') == '10' and
            sql("SELECT COUNT(*) FROM information_schema.tables WHERE " + where + " AND table_name='dr_host_program';") == '1',
            'Expected ten installed tables including node program history with correct charset')
    original = snapshot(app, uid)
    auth = re.search(rb'(?m)^auth_secret\s*=\s*(\S+)', original['app.ini'])
    require(auth and len(auth[1]) >= 16, 'Missing persistent auth secret')
    forbidden = [password.encode(), admin.encode(), auth[1], b'PRIVATE KEY-----']
    for key in KEYS:
        require(b'PRIVATE KEY-----' in original[key], 'Expected PEM key: ' + key)
        forbidden.append(original[key].splitlines()[1])
    for cert in CERTS:
        require(b'BEGIN CERTIFICATE' in original[cert], 'Expected PEM certificate: ' + cert)
    print('Vue, NOTICE, API install, admin, CAPTCHA, private credentials and 10',
          'PostgreSQL' if pg else 'utf8mb4', 'tables verified', flush=True)

    # No login or authentication changes: insert a job only in this disposable DB.
    sql("INSERT INTO dr_task (name,spec,protocol,command,status,notify_status,created) "
        f"VALUES ('http-probe','*/2 * * * * *',1,'{BASE}{STATUS}',1,0,NOW());")
    for event in ('restart', 'recreate'):
        if event == 'restart':
            docker('restart', app)
        else:
            docker('stop', app)
            check_logs(app, forbidden)
            scheduler.close()
            app = create(scheduler, *options, image_id)
        check_install(app, sql)
        require(snapshot(app, uid) == original, 'Configuration or identity changed on ' + event)
        check_schedule(sql)
        print(event, 'preserved installation, account, identity and task', flush=True)

    damaged = 'identity/bundle/ca.key'
    docker('exec', app, 'sh', '-ec', 'printf corrupt > /app/conf/' + damaged)
    docker('restart', app)
    code = int(docker('wait', app, timeout=20))
    require(0 < code < 126, 'Damaged identity must cause startup failure')
    require(snapshot(app, uid) == {**original, damaged: b'corrupt'}, 'Damaged identity was rewritten')
    check_logs(app, forbidden)
    print('Corrupt signing key rejected without replacement; scheduler logs checked', flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--image', default='gocron-run:verify')
    parser.add_argument('--db', choices=IMAGES, default='mysql57')
    args = parser.parse_args()
    with ExitStack() as fixtures:
        run(fixtures, args.image, args.db)
    print('PASS:', args.db, 'fixtures removed')
