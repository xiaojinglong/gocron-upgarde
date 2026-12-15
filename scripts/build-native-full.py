"""Offline release build: python scripts/build-native-full.py [--version 1.5.3].

Docker must have a Go Alpine build image containing scanelf and a file proxy
image with locked modules under /go/pkg/mod/cache/download. No live containers
or local developer caches are used. The input is a new allowlisted snapshot.
"""
import argparse
import hashlib
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]


def run(*args, **kw):
    return subprocess.run(args, check=True, **kw)


def build(a):
    if not re.fullmatch(r'\d+\.\d+\.\d+', a.version):
        raise ValueError('expected a numeric semantic version')
    for ref in (a.go_image, a.proxy_image):
        if not re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_./:@-]*', ref):
            raise ValueError('invalid image reference')
    tags = [run('docker','image','inspect','--format','{{.Id}}',r,capture_output=True,text=True).stdout.strip() for r in (a.go_image,a.proxy_image)]
    print('toolchain and module proxy image IDs:', *tags, flush=True)
    with tempfile.TemporaryDirectory(prefix='gocron-native-') as tmp:
        ctx = Path(tmp); src = ctx/'src'; out = ctx/'out'; out.mkdir()
        fixed = ['LICENSE','NOTICE','THIRD_PARTY_NOTICES.md','notices.go','go.mod','go.sum','docs/changes.md','docs/install-native-full.md']
        paths = run('git','-C',str(ROOT),'ls-files','-z','--cached','--others','--exclude-standard','--','cmd','internal','docs/licenses',capture_output=True).stdout.decode().split('\0')
        for name in fixed + [n for n in paths if (n.startswith(('cmd/gocron/','cmd/node/','cmd/node-bundle-build/','internal/')) and n.endswith('.go') and not n.endswith('_test.go')) or (n.startswith('docs/licenses/') and n.endswith(('.md','.txt')))]:
            p = ROOT/name
            if (p.resolve() != p or any(s.startswith('.') for s in p.relative_to(ROOT).parts)):
                raise ValueError(f'unexpected source path: {name}')
            dest = src/name; dest.parent.mkdir(parents=True,exist_ok=True); shutil.copyfile(p,dest)
        for name in ['native-full-build.sh','native-full-start.sh']:
            (ctx/name).write_bytes((ROOT/'scripts'/name).read_bytes().replace(b'\r\n',b'\n'))
        # BuildKit bind mounts expose only the specified subdirectory, not any
        # previous Go build cache or application files from the proxy image.
        (ctx/'Dockerfile').write_text(f'''FROM {a.proxy_image} AS proxy
FROM {a.go_image} AS build
COPY src/ /input/
COPY native-full-build.sh native-full-start.sh /tools/
RUN --network=none --mount=type=bind,from=proxy,source=/go/pkg/mod/cache/download,target=/proxy sh /tools/native-full-build.sh {a.version}
FROM scratch
COPY --from=build /result/ /
''',encoding='ascii')
        run('docker','buildx','build','--platform','linux/amd64','--progress=plain','--no-cache','--output',f'type=local,dest={out}',str(ctx))
        name = f'gocron-native-full-v{a.version}-linux-amd64.tar.gz'
        archive = out/name
        with archive.open('rb') as f: digest = hashlib.file_digest(f,'sha256').hexdigest()
        release = ROOT/'release'; release.mkdir(exist_ok=True)
        (out/(name+'.sha256')).write_bytes(f'{digest}  {name}\n'.encode())
        for n in (name,name+'.sha256'): shutil.move(str(out/n),str(release/n))
        print(f'{digest}  {release/name}')


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--version',default='1.5.3'); p.add_argument('--go-image',default='golang:1.27-alpine'); p.add_argument('--proxy-image',default='gc152-source:builder')
    build(p.parse_args())
