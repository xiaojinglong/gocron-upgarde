"""Generate Go notices with Python 3.9+ and Docker from a read-only checkout."""
import argparse
import base64
from collections import Counter
import hashlib
import io
import json
from pathlib import Path
import re
import subprocess
import tarfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / 'docs/licenses/go'
TARGETS = ['linux/amd64', 'linux/arm64', 'darwin/amd64', 'windows/amd64']
GO = 'Go runtime and standard library'
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--cache', help='optional read-only Docker module volume')
parser.add_argument('--image', default='golang:1.27-alpine')
parser.add_argument('--check', action='store_true')
args = parser.parse_args()

# The temporary container uses its own writable cache; neither the module cache
# volume nor the checkout (including go.sum) is ever mounted read-write.
collect = r'''
set -eu
mkdir /tmp/audit
cd /tmp/audit
cp /src/go.mod /src/go.sum .
go mod download
go mod verify >&2
go mod edit -json > config
go list -mod=readonly -m all > graph
go env GOVERSION > version
cd /src
for target do
    export GOOS=${target%/*} GOARCH=${target#*/}
    for app in gocron node; do
        go list -mod=readonly -deps -f '{{with .Module}}{{.Path}} {{.Version}} {{end}}{{.ImportPath}}' ./cmd/$app > /tmp/audit/$app-$GOOS-$GOARCH
    done
done
export GOOS=linux GOARCH=amd64
go list -mod=readonly -deps -test -f '{{with .Module}}{{.Path}} {{.Version}} {{end}}{{.ImportPath}}' ./... > /tmp/audit/tests
go list -mod=readonly -deps -f '{{with .Module}}{{.Path}} {{.Version}} {{end}}{{.ImportPath}}' ./... > /tmp/audit/packages
cd /usr/local/go
cp --parents LICENSE PATENTS src/vendor/golang.org/x/*/LICENSE src/vendor/golang.org/x/*/PATENTS /tmp/
cd /tmp
ln -s /go/pkg/mod/cache/download download
tar chf - LICENSE PATENTS src audit download
'''
cmd = ['docker', 'run', '--rm', '-v', f'{ROOT}:/src:ro', '-e', 'CGO_ENABLED=0',
       '-e', 'GOWORK=off', '-e', 'GOTOOLCHAIN=local']
if args.cache:
    cmd.extend(['-v', args.cache + ':/cache:ro', '-e',
                'GOPROXY=file:///cache/cache/download,https://proxy.golang.org'])
data = subprocess.check_output(cmd + [args.image, 'sh', '-c', collect, 'audit', *TARGETS])
with tarfile.open(fileobj=io.BytesIO(data)) as tar:
    inputs = {f.name: tar.extractfile(f).read() for f in tar if f.isfile() and
              (not f.name.startswith('download/') or f.name.endswith('.zip'))}
del data
config = json.loads(inputs['audit/config'])
if config.get('Replace') or config.get('Exclude'):
    raise SystemExit('Module replacements/exclusions need review')
modules = {item['Path']: item for item in config['Require']}
main = config['Module']['Path']
graph = dict(line.split() for line in inputs['audit/graph'].decode().splitlines() if line != main)
sums = {(p, v): h for p, v, h in (line.split() for line in (ROOT / 'go.sum').read_text().splitlines())}
version = inputs['audit/version'].decode().strip()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def archive(p):
    v = modules[p]['Version']
    if graph[p] != v:
        raise SystemExit('Unexpected selected version for ' + p)
    with zipfile.ZipFile(io.BytesIO(inputs.pop('download/' + archives[p]))) as z:
        manifest = hashlib.sha256()
        files = {}
        for filename in sorted(z.namelist()):
            content = z.read(filename)
            manifest.update(f'{digest(content)}  {filename}\n'.encode())
            files[filename.removeprefix(f'{p}@{v}/')] = content
        if 'h1:' + base64.b64encode(manifest.digest()).decode() != sums[p, v]:
            raise SystemExit('Checksum mismatch: ' + p)
        return files


def usage(key):
    result = set()
    for line in inputs['audit/' + key].decode().splitlines():
        fields = line.split()
        if len(fields) < 3 or fields[0] == main:
            continue
        p, v, package = fields[:3]
        if p not in modules or graph[p] != v:
            raise SystemExit('Unreviewed module: ' + line)
        result.add(p)
        packages.add(package)
    return result


archives = {p: re.sub('[A-Z]', lambda m: '!' + m[0].lower(), p) + '/@v/' + m['Version'] + '.zip'
            for p, m in modules.items()}
packages = set()
builds = {app: [usage(app + '-' + target.replace('/', '-')) for target in TARGETS]
          for app in ('gocron', 'node')}
production = set.union(*builds['gocron'], *builds['node'])
other = usage('packages') - production
tests = usage('tests') - production - other

# Fingerprints of reviewed upstream texts, not guesses based on the module name.
review = {
    'Apache-2.0': '9ff562631a04 73ba74dfaa52 c71d239df917 7ec9661a8afa cfc7749b96f6 f6918bd93ffe c73156629ac2 2252a5b1e2b1',
    'MIT': '13b39bb3381d fe26ca41577b 8f6505814787 97124ae88383 51a0c9ec7f8b da277af11b85 8582c87d9a6b 10fa24a602fd d4ff111fa30a f566a9f97bac 95b8ef9c4137',
    'BSD-3-Clause': 'c0272b9526f5 1cf12988ee58 41289a3aae88 8778a9fc1eaf 911f8f578293 4835612df009 14a34c4db2d2 2d36597f7117 a0d66bad2d47 6a358d2540ca f69f157b0be7 08683b14bda8',
    'MPL-2.0': 'fab3dd6bdab2',
    'BSD-3-Clause + Apache-2.0 + MIT': '0d9e582ee4bf',
}
families = {fp: name for name, hashes in review.items() for fp in hashes.split()}
pattern = re.compile(r'(?i)^(licen[cs]e|notice|patents?|copying|copyright|unlicense|third.party)(\W.*|s)?$')
texts = {}
inventory = []
nested = []


def evidence(p, files):
    links = []
    family = None
    for k, content in sorted(files.items()):
        base = k.split('/')[-1]
        if not pattern.match(base) or base.endswith('.go'):
            continue
        fp = digest(content)[:12]
        kind = families.get(fp)
        if base.lower().startswith(('notice', 'patent')):
            kind = base.split('.')[0].upper()
        if not kind:
            raise SystemExit(f'Review required: {p}/{k} {fp}')
        path = 'texts/' + fp + '.txt'
        if texts.setdefault(path, content) != content:
            raise SystemExit('Hash collision')
        link = f'[{k}]({path})'
        if '/' in k:
            prefix = p + '/' + k.rsplit('/', 1)[0]
            used = any(pkg == prefix or pkg.startswith(prefix + '/') for pkg in packages)
            status = 'selected' if used else 'not selected'
            if p == GO:
                status = 'toolchain copy'
            nested.append(f'| {p} | {link} | {kind} | {status} |')
        else:
            links.append(link)
            if base.lower().startswith('license'):
                family = kind
    if not family:
        raise SystemExit('Missing license for ' + p)
    return family, ' · '.join(links)


def selected(app, p):
    labels = [target for target, group in zip(TARGETS, builds[app]) if p in group]
    return 'all' if len(labels) == len(TARGETS) else ', '.join(labels) or '—'


runtime, links = evidence(GO, {k: v for k, v in inputs.items() if not k.startswith(('audit/', 'download/'))})
counts = Counter()
for p, mod in sorted(modules.items()):
    family, evidence_links = evidence(p, archive(p))
    relationship = 'indirect' if mod.get('Indirect') else 'direct'
    counts[relationship] += 1
    scope = ('command' if p in production else 'other package' if p in other else
             'test only' if p in tests else 'requirement only')
    counts[scope] += 1
    url = 'https://proxy.golang.org/' + archives[p]
    inventory.append(f"| [{p}]({url}) | {graph[p]} | {relationship} | {scope} | {selected('gocron', p)} | {selected('node', p)} | {family} | {evidence_links} |")
print(counts, 'unique texts:', len(texts))

mysql = 'github.com/go-sql-driver/mysql'
unused = sorted(graph.keys() - modules.keys())
summary = '\n'.join(f'| {t} | {len(builds["gocron"][i])} | {len(builds["node"][i])} |'
                    for i, t in enumerate(TARGETS))
metadata = '\n'.join(f'| {p} | {graph[p]} |' for p in unused)
readme = f'''# Go 依赖许可与源代码 / Go dependency notices

发行时请完整保留此目录，包括 `texts/` 中的许可证、专利授权和 NOTICE。各模块按各自条款授权，不因主程序许可而改变。

**MySQL 驱动源代码 / Source availability (MPL-2.0).** This distribution uses the unmodified
`{mysql}` {graph[mysql]}. The complete source of the covered files is available free of charge
under MPL-2.0: [下载对应版本源代码 / source ZIP](https://proxy.golang.org/{archives[mysql]}).
也可运行 `go mod download -json {mysql}@{graph[mysql]}`。若修改驱动文件，须另行提供实际发行版本的受覆盖源文件、保留声明并更新此链接；请在每次发布时验证下载可用性。

## 范围和证据

- [Go {version}](https://go.googlesource.com/go/+/refs/tags/{version}/) runtime / standard library: {runtime} · {links}。下表不重复计算标准库。
- `go.mod` 的 {len(modules)} 项要求（直接 {counts['direct']}，间接 {counts['indirect']}）：{len(production)} 项进入至少一个命令的编译依赖，{len(other)} 项仅见于其他普通包，{len(tests)} 项仅见于测试，{counts['requirement only']} 项未在所查包中使用。直接或间接以 `// indirect` 为准，与是否编译独立。
- `go list -mod=readonly -deps ./cmd/gocron` 和 `./cmd/node`，CGO_ENABLED=0、默认标签。**all** 指下列四个目标均选中，— 指均未选中。按包编译依赖计，不代表链接器保留每个符号。其他普通包和测试分别用 Linux/amd64 的 `go list -deps ./...` 与 `go list -deps -test ./...` 差集识别。不同平台、标签、CGO 或另行引入的工具需重审。
- 模块名链接为与仓库 `go.sum` 的 h1 一致的版本归档；许可链接文字是归档内路径，文件名取原文 SHA-256 前 12 位，相同原文共享。共 {len(texts)} 份不同文本。保留 gRPC NOTICE 和各 PATENTS。Xorm 系列 BSD 模板中的占位符按原文保留。压缩库根许可汇编了多种条款，并非任选一种。
- 已移除无根许可文件的旧依赖 `github.com/Tang-RoseChild/mahonia`，本清单不对旧版产物作授权判断。此处不包括前端、基础镜像、系统组件或其他独立工具。

| Target | gocron | gocron-node |
| --- | ---: | ---: |
{summary}

## 模块 / Modules

| Module / source | Version | go.mod | Scope | gocron | gocron-node | Root license | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- |
{chr(10).join(inventory)}

## 子目录与内含副本 / Nested terms

下表也保留未编入的子目录文本以便追溯。selected 表示该目录或下级有包被上述检查选中，不表示目录下所有文件均被使用。toolchain copy 为 Go 自带的副本，不另计入模块总数。

| Source | Path | Terms | Scope |
| --- | --- | --- | --- |
{chr(10).join(nested)}

## 仅模块图 / Graph metadata only

`go list -mod=readonly -m all` 包括主模块和 {len(graph)} 个外部模块。除上述明确要求外，以下 {len(unused)} 项仅见于传递模块图，未提供上述编译或测试包。版本元数据不是分发源码或二进制的证据；未将其源码许可纳入本次审查，如实际引入须重新核对。

| Indirect module | Selected version |
| --- | --- |
{metadata}

## 复核 / Reproduction

在源码根目录运行 `python scripts/audit-go-licenses.py --check`（Python 3.9+、Docker、网络，默认镜像 `golang:1.27-alpine`，可用 `--image` 指定对应工具链）。去掉 `--check` 重新生成；可加 `--cache VOLUME` 只读复用模块缓存。脚本在临时容器中下载并验证模块，按文件名扫描归档中各级许可证、NOTICE、版权和专利文件，遇到未审阅的许可指纹会停止。升级时还应检查新文件头、嵌入资源及源码提供义务。仅凭文件名和指纹不能排除所有特殊条款。
'''
outputs = {**texts, 'README.md': readme.encode()}
for name, content in outputs.items():
    path = OUT / name
    if args.check:
        if not path.is_file() or path.read_bytes() != content:
            raise SystemExit('Missing or changed: ' + name)
    else:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content)
for path in (OUT / 'texts').glob('*.txt'):
    if path.relative_to(OUT).as_posix() not in outputs:
        raise SystemExit('Review stale text: ' + path.name)
