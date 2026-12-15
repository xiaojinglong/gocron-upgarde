"""Collect Alpine 3.24 sources from a local Docker image, without running it."""
import gzip
import hashlib
import io
import json
import re
import subprocess
import sys
import tarfile
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


def require(ok, message):
    if not ok:
        raise ValueError(message)


def inventory(image):
    image_id = subprocess.check_output(['docker', 'image', 'inspect', '--format', '{{.Id}}', image], text=True).strip()
    raw = subprocess.check_output(['docker', 'save', image_id])
    with tarfile.open(fileobj=io.BytesIO(raw)) as archive:
        entry, = json.load(archive.extractfile('manifest.json'))
        metadata = {}
        for path in entry['Layers']:
            with tarfile.open(fileobj=io.BytesIO(archive.extractfile(path).read())) as layer:
                for member in layer:
                    if member.name in ('lib/apk/db/installed', 'etc/alpine-release'):
                        metadata[member.name] = layer.extractfile(member).read().decode().strip()
    release = metadata['etc/alpine-release']
    require(re.fullmatch(r'3\.24\.\d+', release), release)
    packages = []
    for block in metadata['lib/apk/db/installed'].split('\n\n'):
        fields = dict(re.findall(r'^([PVLocA]):(.+)$', block, re.M))
        packages.append(dict(zip(('name', 'version', 'license', 'origin', 'commit', 'arch'),
                                 (fields[k] for k in 'PVLocA'))))
    return dict(image_id=image_id, alpine=release, packages=packages)


def fetch(url):
    for attempt in range(3):
        try:
            with urllib.request.urlopen(url, timeout=60) as response:
                return response.read()
        except OSError:
            if attempt == 2:
                raise


def collect(key):
    origin, commit, version = key
    require(re.fullmatch('[a-z0-9-]+', origin) and re.fullmatch('[a-f0-9]{40}', commit), key)
    url = f'https://gitlab.alpinelinux.org/alpine/aports/-/archive/{commit}/aports-{commit}.tar.gz?path=main/{origin}'
    prefix = f'aports-{commit}-main-{origin}/main/{origin}/'
    files = {}
    with tarfile.open(fileobj=io.BytesIO(fetch(url))) as port:
        require(port.pax_headers.get('comment') == commit, url)
        for item in port:
            if item.isdir():
                continue
            name = item.name.removeprefix(prefix)
            require(item.name.startswith(prefix) and '/' not in name and '\\' not in name, item.name)
            if item.issym():
                require(item.linkname in files, item.name)
                files[name] = files[item.linkname]  # materialize local packaging symlinks
                continue
            require(item.isfile(), item.name)
            files[name] = (port.extractfile(item).read(), item.mode & 0o777)
    build = files['APKBUILD'][0].decode()
    ver, rev = version.rsplit('-r', 1)
    for field in ('pkgver=' + ver, 'pkgrel=' + rev):
        require(field in build.splitlines(), (origin, field))
    sums = re.findall(r'^([a-f0-9]{128})  (\S+)$', build, re.M)
    require(sums or origin == 'alpine-base', origin)
    downloads = {}
    for checksum, name in sums:
        require(re.fullmatch(r'[a-zA-Z0-9_@.+-]+', name) and name not in ('.', '..'), name)
        if name not in files:
            link = 'https://distfiles.alpinelinux.org/distfiles/v3.24/' + name
            files[name] = (fetch(link), 0o644)
            downloads[name] = link
        require(hashlib.sha512(files[name][0]).hexdigest() == checksum, (origin, name))
    print(origin, version, len(sums), 'SHA512 checks passed', flush=True)
    return origin, {f'main/{origin}/{k}': v for k, v in files.items()}, dict(aports=url, distfiles=downloads, checks=len(sums))


def main(image):
    manifest = inventory(image)
    origins = sorted({(p['origin'], p['commit'], p['version']) for p in manifest['packages']})
    require(len(origins) == len({key[0] for key in origins}), 'mixed revisions')
    files = {}
    manifest['sources'] = {}
    with ThreadPoolExecutor(5) as pool:
        jobs = [pool.submit(collect, key) for key in origins]
        for job in jobs:
            if job.exception():
                print(origins[jobs.index(job)], job.exception(), flush=True)
        for job in jobs:
            origin, entries, info = job.result()
            files.update(entries)
            manifest['sources'][origin] = info
    licenses = {'GPL-2.0-only': 'aaf135472f81c5b4a0dca9367e5bb5e9750032b5bebe5442b36e4c0a47430df3',
                'MPL-2.0': '66a3107d5ad6a058aab753eaac2047ccb2ed0e39465dd0fe5844da3e300d5172'}
    for name, digest in licenses.items():
        text = fetch(f'https://raw.githubusercontent.com/spdx/license-list-data/v3.26.0/text/{name}.txt')
        require(hashlib.sha256(text).hexdigest() == digest, name)
        files[f'LICENSES/{name}.txt'] = (text, 0o644)
    files['manifest.json'] = ((json.dumps(manifest, indent=2, sort_keys=True) + '\n').encode(), 0o644)
    files['README.txt'] = (b'''Alpine package sources: see manifest.json for installed packages and exact aports commits.
Each main/<origin>/ directory contains the Alpine packaging and all SHA512-listed inputs.
Upstream license notices are preserved inside the respective source archives.
Verify from this directory with sha256sum -c SHA256SUMS.
To rebuild a package in a disposable Alpine 3.24 build environment for the listed arch,
configure alpine-sdk and an unprivileged abuild account with a signing key, then:
  cd main/<origin>
  export SRCDEST="$PWD"
  abuild verify && abuild -r
Build dependencies are not bundled. See https://wiki.alpinelinux.org/wiki/Creating_an_Alpine_package
''', 0o644)
    sums = ''.join(f'{hashlib.sha256(data).hexdigest()}  {name}\n' for name, (data, _) in sorted(files.items()))
    files['SHA256SUMS'] = (sums.encode(), 0o644)
    buffer = io.BytesIO()
    with gzip.GzipFile(fileobj=buffer, mode='wb', mtime=0, compresslevel=6) as stream:
        with tarfile.open(fileobj=stream, mode='w|') as archive:
            for name, (data, mode) in sorted(files.items()):
                member = tarfile.TarInfo(name)
                member.size, member.mode = len(data), mode
                archive.addfile(member, io.BytesIO(data))
    path = Path(__file__).resolve().parents[1] / 'release' / 'alpine-sources.tar.gz'
    path.parent.mkdir(exist_ok=True)
    path.write_bytes(buffer.getvalue())
    with tarfile.open(path) as archive:
        require(archive.getnames() == sorted(files), 'member list')
        for name, (data, _) in sorted(files.items()):
            require(archive.extractfile(name).read() == data, name)
    print(path, hashlib.sha256(path.read_bytes()).hexdigest())


if __name__ == '__main__':
    main(sys.argv[1] if len(sys.argv) > 1 else 'gocron-run:v1.5.1')
