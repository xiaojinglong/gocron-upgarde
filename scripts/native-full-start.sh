#!/bin/sh
set -eu
umask 077
cd -P "$(dirname "$0")"
base=$(pwd -P)
export GOCRON_NATIVE_RUNTIME="$base/runtime" GOCRON_NODE_BUNDLE_BUILDER="$base/node-bundle-build" GOCRON_DOCKER_AUTO_TLS=1
host=127.0.0.1
for arg do
  case "$arg" in --host|--host=*|-host|-host=*) host=; break;; esac
done
if [ -n "$host" ]; then set -- --host "$host" "$@"; fi
exec "$base/gocron" web "$@"
