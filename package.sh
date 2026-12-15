#!/usr/bin/env bash
# Package the already embedded UI. Prefer `make package` to rebuild it first.
set -euo pipefail
cd "$(dirname "$0")"
platforms=$(go env GOHOSTOS)
architectures=$(go env GOHOSTARCH)
version=$(awk -F '"' '/AppVersion[[:space:]]*=/ { print $2; exit }' cmd/gocron/gocron.go)
while getopts 'a:p:v:' opt; do
  case "$opt" in
    a) architectures=$OPTARG ;;
    p) platforms=$OPTARG ;;
    v) version=$OPTARG ;;
    *) exit 2 ;;
  esac
done
version=${version#v}
[[ $version =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || { echo 'Expected numeric version, e.g. v1.5' >&2; exit 2; }
read -ra systems <<< "${platforms//,/ }"
read -ra cpus <<< "${architectures//,/ }"
(( ${#systems[@]} && ${#cpus[@]} )) || exit 2
for os in "${systems[@]}"; do
  case "$os" in linux|darwin|windows) ;; *) echo "Unsupported OS: $os" >&2; exit 2 ;; esac
done
for arch in "${cpus[@]}"; do
  case "$arch" in amd64|arm64|386) ;; *) echo "Unsupported architecture: $arch" >&2; exit 2 ;; esac
done
revision=$(git rev-parse --short HEAD 2>/dev/null || echo source)
if [[ $revision != source ]] && ! git diff --quiet HEAD --; then revision+=-dirty; fi
stamp=$(date -u '+%Y-%m-%d %H:%M:%S')
flags="-s -w -X main.AppVersion=$version -X 'main.BuildDate=$stamp' -X main.GitCommit=$revision"
mkdir -p release
stage=$(mktemp -d "$PWD/release/.build.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
artifacts=()
for os in "${systems[@]}"; do
  for arch in "${cpus[@]}"; do
    for program in gocron gocron-node; do
      pkg=gocron
      [[ $program != gocron-node ]] || pkg=node
      dir="$program-$os-$arch"
      dest="$stage/$dir"
      mkdir -p "$dest/docs"
      ext=''
      [[ $os != windows ]] || ext=.exe
      CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false -ldflags "$flags" -o "$dest/$program$ext" "./cmd/$pkg"
      cp LICENSE NOTICE THIRD_PARTY_NOTICES.md "$dest/"
      cp -R docs/licenses docs/changes.md docs/install-native.md docs/node-request-signing.md "$dest/docs/"
      cp docs/install-native.md "$dest/INSTALL.md"
      file="$program-v$version-$os-$arch"
      if [[ $os == windows ]]; then
        file+=.zip
        (cd "$stage" && zip -qr "$file" "$dir")
      else
        file+=.tar.gz
        tar -czf "$stage/$file" -C "$stage" "$dir"
      fi
      artifacts+=("$file")
    done
  done
done
if command -v sha256sum >/dev/null; then hash=(sha256sum); else hash=(shasum -a 256); fi
(cd "$stage" && "${hash[@]}" "${artifacts[@]}" > SHA256SUMS)
for file in "${artifacts[@]}" SHA256SUMS; do
  cp "$stage/$file" "release/$file"
  echo "release/$file"
done
