"""Exercise the scheduler built from this checkout. Supply a local Alpine node
image with --shell-image for a fully offline build of the test-only derivative.
"""

import argparse
import json
import subprocess
import uuid
from contextlib import ExitStack
from pathlib import Path


def docker(*args, capture=False):
    result = subprocess.run(['docker', *args], check=True, text=True,
                            stdout=subprocess.PIPE if capture else None)
    if capture:
        return result.stdout.strip()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--scheduler', default='gocron-run:verify')
    parser.add_argument('--shell-image', default='alpine:3.24')
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    image = 'gocron-node-test:' + uuid.uuid4().hex
    with ExitStack() as cleanup:
        docker('build', '-f', str(root / 'scripts/test-docker-node.Dockerfile'),
               '-t', image, '--build-arg', 'SCHEDULER=' + args.scheduler,
               '--build-arg', 'SHELL_IMAGE=' + args.shell_image, str(root))
        cleanup.callback(docker, 'image', 'rm', image)
        # Only loopback: no published ports, DNS dependencies or host mounts.
        app = docker('run', '-d', '--network', 'none', image, capture=True)
        cleanup.callback(docker, 'rm', '-fv', app)
        db = docker('run', '-d', '--network', 'container:' + app,
                    '-e', 'MYSQL_RANDOM_ROOT_PASSWORD=yes', '-e', 'MYSQL_DATABASE=fixture',
                    '-e', 'MYSQL_USER=fixture', '-e', 'MYSQL_PASSWORD=fixture_pw',
                    'mysql:8.4', capture=True)
        cleanup.callback(docker, 'rm', '-fv', db)
        docker('exec', db, 'sh', '-ec', '''
            for i in $(seq 1 90); do
                MYSQL_PWD=fixture_pw mysql -h 127.0.0.1 -u fixture -D fixture -e 'SELECT 1' >/dev/null 2>&1 && exit 0
                sleep 1
            done
            exit 1''')
        form = ('db_type=mysql&db_host=127.0.0.1&db_port=3306&db_username=fixture&'
                'db_password=fixture_pw&db_name=fixture&db_table_prefix=dt_&'
                'admin_username=fixtureadmin&admin_password=FixturePass21&'
                'confirm_admin_password=FixturePass21&admin_email=fixture%40localhost.test')
        install = docker('exec', app, 'wget', '-T', '30', '-qO-', '--post-data=' + form,
                         'http://127.0.0.1:5920/api/install/store', capture=True)
        if json.loads(install)['code'] != 0:
            raise RuntimeError('Fixture install failed')
        docker('exec', '-e', 'GOCRON_TEST_DOCKER_NODE=1', app, '/tmp/host.test',
               '-test.v', '-test.timeout=12m', '-test.run=^TestDockerNode$')


if __name__ == '__main__':
    main()
