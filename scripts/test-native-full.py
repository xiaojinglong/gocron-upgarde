"""Verify the delivered archive as an unprivileged user on glibc with no system Go.

Docker is the maintainer's test isolation only, never an end-user dependency.
No host ports, internet access, real databases or production credentials are used.
"""
import argparse
import hashlib
import json
from pathlib import Path
import secrets
import subprocess
import tarfile
import time
from contextlib import ExitStack
from urllib.parse import urlencode
from base64 import urlsafe_b64encode


def docker(*args, data=None, timeout=180):
    return subprocess.run(['docker', *args], input=data, stdout=subprocess.PIPE,
                          check=True, timeout=timeout).stdout


def verify(archive):
    checksum = archive.with_name(archive.name + '.sha256').read_text().split()
    with archive.open('rb') as f:
        actual = hashlib.file_digest(f, 'sha256').hexdigest()
    assert checksum == [actual, archive.name] or checksum == [actual, '*' + archive.name]
    with tarfile.open(archive, 'r:gz') as tar:
        names = set()
        for member in tar:
            name = member.name.removeprefix('./').rstrip('/')
            assert name.split('/')[0] == 'gocron-native-full' and '..' not in name.split('/')
            assert not (member.isdev() or member.isfifo())
            if member.issym() or member.islnk():
                import posixpath
                target = posixpath.normpath(posixpath.join(posixpath.dirname(name) if member.issym() else '', member.linkname))
                assert target.split('/')[0] == 'gocron-native-full'
            assert not name.startswith(('gocron-native-full/conf/', 'gocron-native-full/log/'))
            names.add(name)
        assert all('gocron-native-full/' + n in names for n in ('gocron','node-bundle-build','start.sh','runtime/go/bin/go','runtime/src/go.mod'))
    with ExitStack() as clean:
        # Oracle Linux/glibc 2.17; intentionally no Go compiler and no Docker CLI inside.
        box = docker('run','-d','--pull=never','--network','none','--shm-size=256m','--entrypoint','sh',
                     'mysql:5.7','-c','exec sleep 3600').decode().strip()
        clean.callback(docker,'rm','-fv',box)
        db = docker('run','-d','--pull=never','--network','container:'+box,'-e','MYSQL_RANDOM_ROOT_PASSWORD=yes',
                    '-e','MYSQL_DATABASE=fixture','-e','MYSQL_USER=fixture','-e','MYSQL_PASSWORD=fixture_pw','mysql:8.4').decode().strip()
        clean.callback(docker,'rm','-fv',db)
        docker('cp',str(archive),box+':/tmp/package.tgz')
        home = '/tmp/relocated native/gocron-native-full'
        docker('exec',box,'sh','-ec','mkdir -p "/tmp/relocated native"; chown 10001:10001 "/tmp/relocated native"')
        docker('exec','-u','10001:10001',box,'sh','-ec','test "$(id -u)" = 10001; test ! -e /opt/gocron-node-src; if command -v go || command -v docker; then exit 1; fi; tar --no-same-owner -xzf /tmp/package.tgz -C "/tmp/relocated native"; getconf GNU_LIBC_VERSION')
        def native(*args, **kw):return docker('exec','-u','10001:10001','-w',home,box,*args,**kw)
        def start():
            docker('exec','-d','-u','10001:10001','-w',home,box,'sh','-ec','echo $$ > acceptance.pid; exec ./start.sh')
            for _ in range(45):
                try:
                    result = native('curl','-fsS','http://127.0.0.1:5920/api/install/status')
                    return json.loads(result)['data']
                except (ValueError, subprocess.CalledProcessError):time.sleep(1)
            raise RuntimeError('scheduler not ready')
        assert b'1.5.3' in native('./gocron','--version')
        assert start() is False
        digest_cmd=['sha256sum','conf/identity/client/cert.pem','conf/identity/bundle/ca.pem']
        roots = native(*digest_cmd)
        docker('exec',db,'sh','-ec',"for i in $(seq 1 90); do MYSQL_PWD=fixture_pw mysql -h127.0.0.1 -ufixture fixture -e 'SELECT 1' >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1")
        form = urlencode(dict(db_type='mysql',db_host='127.0.0.1',db_port=3306,db_username='fixture',db_password='fixture_pw',
                              db_name='fixture',db_table_prefix='native_',admin_username='qaadmin',admin_password='FixturePass21',
                              confirm_admin_password='FixturePass21',admin_email='fixture@example.test'))
        assert json.loads(native('curl','-fsS','--data',form,'http://127.0.0.1:5920/api/install/store'))['code']==0
        html = native('curl','-fsS','http://127.0.0.1:5920/');assert b'/public/static/' in html
        assert json.loads(native('curl','-fsS','http://127.0.0.1:5920/api/host/programs/1'))['code']==401
        for arch,machine in [('amd64',62),('arm64',183)]:
            # Use builder environment established by the running launcher, not hardcoded Docker paths.
            script = 'p=$(cat acceptance.pid); root=$(tr "\\000" "\\n" < /proc/$p/environ | sed -n "s/^GOCRON_NATIVE_RUNTIME=//p"); builder=$(tr "\\000" "\\n" < /proc/$p/environ | sed -n "s/^GOCRON_NODE_BUNDLE_BUILDER=//p"); test "$root" = "$PWD/runtime"; test "$builder" = "$PWD/node-bundle-build"; GOCRON_NATIVE_RUNTIME="$root" "$builder" "$1"'
            binary = docker('exec','-i','-u','10001:10001','-w',home,box,'sh','-ec',script,'sh','linux-'+arch,
                            data=urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b'=')+b'\n',timeout=120)
            assert binary[:4]==b'\x7fELF' and int.from_bytes(binary[18:20],'little')==machine
            print('offline ELF',arch,len(binary),flush=True)
        # Exercise the other supported compiler input (self-contained mTLS node).
        # Ephemeral fixture credentials are created in the test environment, never bundled.
        native('sh','-ec', '''umask 077
openssl ecparam -name prime256v1 -genkey -noout -out /tmp/test-leaf.key
openssl req -new -key /tmp/test-leaf.key -subj /CN=localhost -out /tmp/test-leaf.csr
printf 'subjectAltName=DNS:localhost\nextendedKeyUsage=serverAuth\nbasicConstraints=CA:FALSE\n' > /tmp/test-leaf.ext
openssl x509 -req -in /tmp/test-leaf.csr -CA conf/identity/bundle/ca.pem -CAkey conf/identity/bundle/ca.key -set_serial 2 -days 1 -extfile /tmp/test-leaf.ext -out /tmp/test-leaf.crt''')
        pem=lambda path:native('dd','if='+path,'status=none').decode()
        identity=dict(id=1, port=6499, key=urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b'=').decode(),
                      cert_pem=pem('/tmp/test-leaf.crt'), key_pem=pem('/tmp/test-leaf.key'),
                      client_ca_pem=pem('conf/identity/bundle/client-ca.pem'))
        docker('exec','-i','-u','10001:10001','-w',home,box,'sh','-ec',script+' > /tmp/test-standalone; chmod 700 /tmp/test-standalone',
               'sh','linux-amd64',data=json.dumps(identity).encode(),timeout=120)
        docker('exec','-d','-u','10001:10001','-w',home,box,'/tmp/test-standalone')
        native('sh','-ec', '''for i in $(seq 1 20); do
  if openssl s_client -connect 127.0.0.1:6499 -cert conf/identity/client/cert.pem -key conf/identity/client/key.pem -CAfile conf/identity/bundle/ca.pem -alpn h2 </dev/null >/tmp/test-handshake 2>/dev/null && grep -q 'Verify return code: 0 (ok)' /tmp/test-handshake && grep -q 'ALPN protocol: h2' /tmp/test-handshake; then exit 0; fi
  sleep 1; done; exit 1''')
        print('standalone node compiled, started without arguments and negotiated mTLS/h2',flush=True)
        native('sh','-ec','p=$(cat acceptance.pid); kill -TERM "$p"; for i in $(seq 1 30); do if ! kill -0 "$p" 2>/dev/null || test "$(awk \'{print $3}\' /proc/$p/stat 2>/dev/null)" = Z; then exit 0; fi; sleep 1; done; exit 1')
        assert start() is True and roots == native(*digest_cmd)
        print('PASS: native glibc install, UI, auth boundary, two offline compiles, restart and identity persistence; sha256='+actual,flush=True)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__); parser.add_argument('archive',type=Path)
    verify(parser.parse_args().archive.resolve(strict=True))
