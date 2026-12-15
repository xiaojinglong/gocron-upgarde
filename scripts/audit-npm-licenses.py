"""Verify npm archives, record license texts and trace the Vite browser build."""
import argparse
import base64
import collections
import concurrent.futures
import gzip
import hashlib
from http.client import HTTPException
import io
import json
import os
from pathlib import Path
import re
import subprocess
import tarfile
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
WEB = ROOT / 'web/vue'
OUT = ROOT / 'docs/licenses/npm'
LOCK = json.loads((WEB / 'package-lock.json').read_bytes())['packages']
PROJECT = LOCK.pop('')
DEFAULT_CACHE = Path(os.environ['LOCALAPPDATA']) / 'npm-cache' if os.name == 'nt' else Path.home() / '.npm'
CACHE = Path(os.getenv('npm_config_cache', DEFAULT_CACHE)) / '_cacache/content-v2/sha512'


def archive(entry):
    algorithm, encoded = entry['integrity'].split('-', 1)
    url = entry['resolved']
    if algorithm != 'sha512' or not url.startswith('https://registry.npmjs.org/'):
        raise ValueError(url)
    digest = base64.b64decode(encoded, validate=True).hex()
    cached = CACHE / digest[:2] / digest[2:4] / digest[4:]
    if cached.is_file():
        data = cached.read_bytes()
    else:
        for attempt in range(4):
            try:
                with urllib.request.urlopen(url, timeout=90) as response:
                    data = response.read()
                break
            except (OSError, HTTPException) as error:
                if attempt == 3:
                    raise RuntimeError(url) from error
    if hashlib.sha512(data).hexdigest() != digest:
        raise ValueError('Integrity mismatch: ' + url)
    return tarfile.open(fileobj=io.BytesIO(data), mode='r:gz')


def inspect(path):
    entry = LOCK[path]
    name = entry.get('name', path.split('node_modules/')[-1])
    texts = {}
    with archive(entry) as tar:
        manifest_path, = (n for n in tar.getnames() if re.fullmatch(r'[^/]+/package.json', n))
        manifest = json.load(tar.extractfile(manifest_path))
        for field, value in [('name', name), ('version', entry['version']), ('license', entry['license'])]:
            if manifest.get(field) != value:
                raise ValueError(f'{path}: {field} {manifest.get(field)} != {value}')
        for item in tar:
            if item.isfile() and re.search(r'licen[cs]e|notice|copying|copyright|patents|third.party', item.name, re.I):
                data = tar.extractfile(item).read()
                if item.name.endswith('.gz'):
                    data = gzip.decompress(data)
                texts[item.name.split('/', 1)[-1]] = data.decode('utf-8-sig')
        if name in ('agent-base', 'https-proxy-agent'):
            readme = tar.extractfile('package/README.md').read().decode()
            texts['README.md#License'] = readme[readme.index('(The MIT License)'):]
        if name == 'normalize-wheel-es':
            source = 'dist/index.mjs.map'
            contents = json.load(tar.extractfile('package/' + source))['sourcesContent']
            texts[source + ' (headers)'] = '\n'.join(s[:s.index('*/')+2] for s in contents)
        if name == '@vue/devtools-api' and entry['version'] == '6.6.4':
            # Registry gitHead for 6.6.4; this package omits the monorepo license.
            url = 'https://raw.githubusercontent.com/vuejs/vue-devtools/df6ab6bb7791a7a525a97990de73b3ea5e9a1941/LICENSE'
            with urllib.request.urlopen(url, timeout=30) as response:
                data = response.read()
            if hashlib.sha256(data).hexdigest() != '050bbca6960784db52ff387271bf2ecc5cbed7cf8581b415d528a6ecb6585015':
                raise ValueError(url)
            texts[url] = data.decode()
    return name, path, texts


def browser():
    code = r"""
    import {build} from 'vite';
    import {createHash} from 'node:crypto';
    import {relative} from 'node:path';
    const {output} = await build({build:{write:false},configLoader:'runner',logLevel:'error'});
    const assets = {}, ids = new Set();
    for (const chunk of output) {
      assets[chunk.fileName] = createHash('sha256').update(chunk.code ?? chunk.source).digest('hex');
      for (const id of Object.keys(chunk.modules ?? {})) {
        if (id.includes('/node_modules/')) ids.add(relative('.',id).replaceAll('\\','/'));
        else if (!id.includes('/src/') && !id.endsWith('/index.html')) ids.add(id);
      }
    }
    console.log(JSON.stringify({assets,ids:[...ids]}));
    """
    result = json.loads(subprocess.check_output(['node', '--input-type=module', '-e', code], cwd=WEB))
    runtime = {}
    helpers = {'\0vite/modulepreload-polyfill.js': 'vite', '\0rolldown/runtime.js': 'rolldown',
               '\0plugin-vue:export-helper': '@vitejs/plugin-vue', '__vite-browser-external': 'vite'}
    for module in result['ids']:
        if module in helpers:
            path = 'node_modules/' + helpers[module]
            runtime[path] = 'helper'
        else:
            path = max((p for p in LOCK if module.startswith(p + '/')), key=len)
            runtime[path] = 'module'
    for path in runtime:
        if json.loads((WEB / path / 'package.json').read_bytes())['version'] != LOCK[path]['version']:
            raise ValueError('Installed version mismatch: ' + path)
    return runtime, result['assets']


def generate():
    runtime, assets = browser()
    with concurrent.futures.ThreadPoolExecutor(5) as pool:
        packages = sorted(pool.map(inspect, LOCK))
    rows = ['# npm inventory', '', 'See [scope and exceptions](README.md) and [texts by ID](NOTICES.txt).', '',
            'Package | Version | Relation | Scope | Flags | Browser | SPDX | Evidence',
            '---|---|---|---|---|---|---|---']
    sources = collections.defaultdict(list)
    for name, path, texts in packages:
        entry = LOCK[path]
        version = entry['version']
        identifier = name + '@' + version
        scope = 'dev' if entry.get('dev') else 'devOptional' if entry.get('devOptional') else 'prod'
        relation = 'transitive'
        if path == 'node_modules/' + name:
            for key, label in [('dependencies', 'prod'), ('devDependencies', 'dev')]:
                if name in PROJECT[key]:
                    scope, relation = label, 'direct'
        flags = ', '.join(k for k in ('optional', 'devOptional', 'peer') if entry.get(k))
        evidence = []
        for filename, text in sorted(texts.items()):
            text = '\n'.join(line.rstrip() for line in text.splitlines()).strip()
            sources[text].append(identifier + ' — ' + filename)
            evidence.append(f'T{list(sources).index(text)+1:03d}')
        if not evidence and name.startswith('@rolldown/binding-') and version == LOCK['node_modules/rolldown']['version']:
            evidence.append('see rolldown (related)')
        rows.append(' | '.join([f'[{name}]({entry["resolved"]})', version, relation, scope,
                                flags or '—', runtime.get(path, '—'), entry['license'],
                                ', '.join(evidence) or 'manifest only']))
    rows.extend(['', '## Vite production output (SHA-256)', ''])
    rows.extend(f'- `{file}`: `{digest}`' for file, digest in sorted(assets.items()))
    notices = ['Third-party npm licenses and notices (including build and test dependencies)',
               'Package identifiers and archive paths precede each text. See inventory.md for scope.']
    for i, (text, locations) in enumerate(sources.items(), 1):
        notices.extend(['', f'===== T{i:03d} =====', *locations, '', text])
    print(len(packages), 'packages;', len(sources), 'texts;', collections.Counter(runtime.values()))
    return {'inventory.md': '\n'.join(rows) + '\n', 'NOTICES.txt': '\n'.join(notices) + '\n'}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true', help='compare without writing')
    args = parser.parse_args()
    for filename, content in generate().items():
        target = OUT / filename
        if args.check:
            if target.read_text(encoding='utf8') != content:
                raise SystemExit(f'Stale: {target}')
        else:
            OUT.mkdir(parents=True, exist_ok=True)
            target.write_bytes(content.encode())
