#!/usr/bin/env bash
# Bootstrap a local Compose stack without printing credentials.
set +x
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
fail() { printf '%s\n' "$*" >&2; exit 1; }
for tool in docker openssl curl; do command -v "$tool" >/dev/null || fail "Missing: $tool"; done
docker compose version >/dev/null
export COMPOSE_PROJECT_NAME=${COMPOSE_PROJECT_NAME:-gocron-upgrade-local}
export GOCRON_WEB_PORT=${GOCRON_WEB_PORT:-15920}
export GOCRON_STATE_DIR=${GOCRON_STATE_DIR:-./.local}
[[ $GOCRON_WEB_PORT =~ ^[1-9][0-9]{0,4}$ ]] && (( GOCRON_WEB_PORT <= 65535 )) || fail 'Invalid GOCRON_WEB_PORT'
state=$GOCRON_STATE_DIR
pki=$state/pki
id=$pki/node/signing-node-id
key=$pki/node/signing-key
envfile=$state/compose.env
password=$state/admin-password.txt
base=http://127.0.0.1:$GOCRON_WEB_PORT
unset GOCRON_DB_PASSWORD GOCRON_DB_ROOT_PASSWORD GOCRON_DB_RANDOM_ROOT
compose() { docker compose -f compose.yaml --env-file "$envfile" "$@"; }
http() { curl -q -fsS --noproxy '*' --max-time 30 "$@"; }

# Never provision replacement credentials over a previous installation.
volumes=$(docker volume ls --format '{{.Name}}')
if grep -Fxq -- "${COMPOSE_PROJECT_NAME}_db" <<< "$volumes"; then
    [[ -s $envfile && -f $pki/ready-v2 && -f $pki/bundle/ready ]] || fail 'Existing database but missing local state. Restore the matching state directory.'
    [[ -s $id && -s $key ]] || fail 'Existing database but missing node identity. Restore the matching signing files.'
elif [[ -e $id || -e $key ]]; then
    fail 'Node identity exists but database volume is missing. Check the project name and restore the matching volumes.'
fi

mkdir -p "$state"
if [[ ! -e $envfile ]]; then
    dbpass=$(openssl rand -hex 24)
    rootpass=$(openssl rand -hex 24)
    # Suppress the MySQL image's default random-root-password log message.
    printf 'GOCRON_DB_PASSWORD=%s\nGOCRON_DB_ROOT_PASSWORD=%s\nGOCRON_DB_RANDOM_ROOT=\n' "$dbpass" "$rootpass" > "$envfile"
    unset rootpass
fi

if [[ ! -e $pki ]]; then
    mkdir -p "$pki"/{scheduler,node,bundle}
    (
        cd "$pki"
        printf '[req]\ndistinguished_name=dn\n[dn]\n[ca]\nbasicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign,cRLSign\nsubjectKeyIdentifier=hash\n' > ca.cnf
        openssl req -x509 -newkey rsa:3072 -nodes -keyout ca.key -out ca.pem -days 365 -subj '/CN=GoCron Local CA' -config ca.cnf -extensions ca
        for role in node scheduler; do
            if [[ $role == node ]]; then usage=serverAuth; else usage=clientAuth; fi
            printf 'basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=%s\nsubjectAltName=DNS:%s\n' "$usage" "$role" > "$role.ext"
            openssl req -new -newkey rsa:2048 -nodes -keyout "$role/key.pem" -out "$role.csr" -subj "/CN=$role" -config ca.cnf
            openssl x509 -req -in "$role.csr" -CA ca.pem -CAkey ca.key -CAcreateserial -days 180 -out "$role/cert.pem" -extfile "$role.ext"
        done
        printf '[bundle]\nbasicConstraints=critical,CA:TRUE,pathlen:0\nkeyUsage=critical,keyCertSign,cRLSign\nextendedKeyUsage=serverAuth\nsubjectKeyIdentifier=hash\n' >> ca.cnf
        openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -keyout bundle/ca.key -out bundle/ca.pem -days 365 -subj '/CN=GoCron Node Bundle CA' -config ca.cnf -extensions bundle
        cp ca.pem node/ca.pem
        cp ca.pem bundle/client-ca.pem
        cat ca.pem bundle/ca.pem > scheduler/ca.pem
        touch ready-v2 bundle/ready
    )
fi
[[ -f $pki/ready-v2 && -f $pki/bundle/ready ]] || fail 'Incomplete PKI; check your state directory before retrying.'
openssl verify -purpose sslserver -CAfile "$pki/scheduler/ca.pem" "$pki/node/cert.pem"
openssl verify -purpose sslclient -CAfile "$pki/node/ca.pem" "$pki/scheduler/cert.pem"
# Only these leaf directories are mounted into the non-root containers (UID 10001).
# The private parent remains inaccessible to other host users.
chmod 700 "$pki"
chmod 755 "$pki"/{node,scheduler,bundle}
chmod 644 "$pki"/{node,scheduler}/*.pem "$pki"/bundle/{ca.key,ca.pem,client-ca.pem}

compose up -d --build --wait scheduler
status=$(http "$base/api/install/status")
if [[ $status =~ \"data\"[[:space:]]*:[[:space:]]*false ]]; then
    if [[ ! -e $password ]]; then openssl rand -hex 24 > "$password"; fi
    admin=$(tr -d '\r\n' < "$password")
    dbpass=$(sed -n 's/^GOCRON_DB_PASSWORD=//p' "$envfile" | tr -d '\r')
    [[ $admin =~ ^[a-f0-9]{48}$ && $dbpass =~ ^[a-f0-9]{48}$ ]] || fail 'Unexpected credentials; check the state directory.'
    # Pass the form through stdin, never via command-line arguments.
    printf 'db_type=mysql&db_host=db&db_port=3306&db_username=gocron&db_name=gocron&db_password=%s&admin_username=admin&admin_password=%s&confirm_admin_password=%s&admin_email=admin@localhost.test' "$dbpass" "$admin" "$admin" | http --data-binary @- "$base/api/install/store" >/dev/null
    unset admin dbpass
    status=$(http "$base/api/install/status")
fi
[[ $status =~ \"data\"[[:space:]]*:[[:space:]]*true ]] || fail 'Installation failed. Check the database and scheduler; preserve existing volumes.'
page=$(http "$base/")
[[ $page =~ public/static/[a-zA-Z0-9_./-]+\.js ]] || fail 'Missing UI bundle.'
http "$base/${BASH_REMATCH[0]}" >/dev/null
[[ $(http "$base/api/user/captcha") == *data:image/png\;base64,* ]] || fail 'Missing login challenge.'

if [[ ! -s $id && ! -s $key ]]; then
    identity=$(compose exec -T scheduler /app/gocron provision-local-node)
    [[ $identity =~ ^([1-9][0-9]*)\ ([A-Za-z0-9_-]{43})$ ]] || fail 'Invalid local node identity.'
    printf '%s\n' "${BASH_REMATCH[1]}" > "$id"
    printf '%s\n' "${BASH_REMATCH[2]}" > "$key"
    unset identity
fi
[[ -s $id && -s $key ]] || fail 'Incomplete node identity. Restore it from backup.'
chmod 644 "$id" "$key"
compose up -d --build --wait node
printf 'Web: %s/\n' "$base"
if [[ -s $password ]]; then printf 'Initial admin password file: %s\n' "$password"; fi
