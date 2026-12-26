#!/usr/bin/env bash
set -euo pipefail

k3s_image='rancher/k3s:v1.37.4-k3s1@sha256:df13d70f3ae9f8b4fc60516ef6c78d6f7da7367e41016611ed9a7f2e9b804f9a'
export K3D_IMAGE_TOOLS='ghcr.io/k3d-io/k3d-tools:5.9.0@sha256:c57abce697e66feeb826922718738fe186b47779312d49d4e51e6fb9b8a6f34d'
cert_manager_version='v1.22.0'
cloudnative_pg_version='0.30.0'
barman_cloud_version='0.9.0'

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
root=$(cd "$here/../../../.." && pwd)
chart="$root/deploy/helm/fidraq"
kept="$root/.cache/deploy-test"
logs="${DEPLOY_TEST_LOGS:-$kept/logs}"

keep=false
case "${1:-}" in
  '') ;;
  --keep) keep=true ;;
  *) printf 'Unknown argument %s. The only one is --keep, which leaves the cluster running when the test ends.\n' "$1" >&2; exit 2 ;;
esac

given="${DEPLOY_TEST_KHAZINA_IMAGE:+khazina}${DEPLOY_TEST_DIWAN_IMAGE:+diwan}"
if [ -n "$given" ] && [ "$given" != khazinadiwan ]; then
  printf 'Set both DEPLOY_TEST_KHAZINA_IMAGE and DEPLOY_TEST_DIWAN_IMAGE to test images you already built, or neither to build them here.\n' >&2
  exit 2
fi

cluster="fidraq-deploy-test-$(openssl rand -hex 3)"
node="k3d-$cluster-server-0"
khazina_image="fidraq-deploy-test/khazina:$cluster"
diwan_image="fidraq-deploy-test/diwan:$cluster"
bucket=fidraq-backups
dashboard=dashboard.fidraq.test
api=api.fidraq.test
checkout=checkout.fidraq.test

work=$(mktemp -d -t fidraq-deploy-test.XXXXXX)
kubeconfig="$work/kubeconfig"
export HELM_CONFIG_HOME="$work/helm/config" HELM_CACHE_HOME="$work/helm/cache" HELM_DATA_HOME="$work/helm/data"
started=$(date +%s)
attempted=false
step=''

kubectl() {
  command kubectl --kubeconfig "$kubeconfig" "$@"
}

helm() {
  command helm --kubeconfig "$kubeconfig" "$@"
}

k3d() {
  KUBECONFIG="$kubeconfig" command k3d "$@"
}

say() {
  step="$*"
  printf '[%4ss] %s\n' "$(( $(date +%s) - started ))" "$*"
}

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

wait_until() {
  local problem=$1 seconds=$2 deadline
  shift 2
  deadline=$(( $(date +%s) + seconds ))
  until "$@" > /dev/null 2>&1; do
    if [ "$(date +%s)" -ge "$deadline" ]; then
      "$@" > /dev/null || true
      fail "$problem after $seconds seconds."
    fi
    sleep 1
  done
}

background() {
  local name=$1
  shift
  "$@" > "$work/$name.log" 2>&1 &
  eval "pid_$name=$!"
}

join() {
  local name=$1 problem=$2 pid
  eval "pid=\$pid_$name"
  if ! wait "$pid"; then
    tail -n 40 "$work/$name.log" >&2
    fail "$problem"
  fi
}

drop_logs() {
  rm -rf "$logs/pods" "$logs/resources.txt" "$logs/events.txt" "$logs/pods.txt" "$logs/database.yaml"
}

collect_logs() {
  local namespace pod
  drop_logs
  mkdir -p "$logs/pods"
  kubectl get nodes,pods,deployments,statefulsets,jobs,cronjobs,services,ingresses,persistentvolumeclaims,networkpolicies --all-namespaces -o wide > "$logs/resources.txt" 2>&1
  kubectl get events --all-namespaces --sort-by=.lastTimestamp > "$logs/events.txt" 2>&1
  kubectl describe pods --all-namespaces > "$logs/pods.txt" 2>&1
  kubectl get clusters.postgresql.cnpg.io,backups.postgresql.cnpg.io,scheduledbackups.postgresql.cnpg.io,objectstores.barmancloud.cnpg.io,certificates.cert-manager.io --all-namespaces -o yaml > "$logs/database.yaml" 2>&1
  kubectl get pods --all-namespaces -o jsonpath='{range .items[*]}{.metadata.namespace} {.metadata.name}{"\n"}{end}' | while read -r namespace pod; do
    kubectl --namespace "$namespace" logs "$pod" --all-containers --prefix --timestamps > "$logs/pods/$namespace.$pod.log" 2>&1
    kubectl --namespace "$namespace" logs "$pod" --all-containers --prefix --timestamps --previous > "$logs/pods/$namespace.$pod.previous.log" 2> /dev/null || rm -f "$logs/pods/$namespace.$pod.previous.log"
  done
}

secret_values() {
  kubectl get secrets --all-namespaces -o go-template='{{range .items}}{{if ne .type "helm.sh/release.v1"}}{{range $key, $value := .data}}{{if not (or (eq $key "host") (eq $key "port") (eq $key "dbname") (eq $key "user") (eq $key "username"))}}{{$value}}{{"\n"}}{{$value | base64decode}}{{"\n"}}{{end}}{{end}}{{end}}{{end}}'
}

withhold_secrets() {
  local values="$work/secret-values" patterns="$work/secret-patterns" leaked="$work/leaked" found=0 file
  if ! secret_values > "$values" 2> /dev/null; then
    drop_logs
    printf 'Could not read the cluster to check the logs for secrets, so no logs were kept.\n' >&2
    return 1
  fi
  LC_ALL=C grep -aE '^[^[:space:]]{16,}$' "$values" | LC_ALL=C grep -av '^-----' | LC_ALL=C sort -u > "$patterns"
  if [ ! -s "$patterns" ]; then
    drop_logs
    printf 'The cluster has no secrets to check the logs against, which cannot be right, so no logs were kept.\n' >&2
    return 1
  fi
  LC_ALL=C grep -rlaF -f "$patterns" "$logs" > "$leaked" || found=$?
  [ "$found" -ne 1 ] || return 0
  if [ "$found" -ne 0 ]; then
    drop_logs
    printf 'Could not search the logs for secrets, so no logs were kept.\n' >&2
    return 1
  fi
  while IFS= read -r file; do
    rm -f "$file"
    printf 'Removed %s from the logs: it held the value of a Kubernetes Secret.\n' "${file#"$logs"/}" >&2
  done < "$leaked"
  printf 'Something wrote a secret where logs are kept. Find what printed it and stop it; these logs are public on GitHub.\n' >&2
  return 1
}

finish() {
  local status=$?
  trap - EXIT
  trap '' INT TERM
  set +e
  jobs -p | xargs kill 2> /dev/null
  wait 2> /dev/null
  if [ -s "$kubeconfig" ]; then
    if [ "$status" -ne 0 ]; then
      printf '\nFailed while: %s\n\n' "$step" >&2
      kubectl get pods --all-namespaces -o wide >&2
      kubectl get events --all-namespaces --field-selector type!=Normal --sort-by=.lastTimestamp 2>&1 | tail -n 30 >&2
    fi
    collect_logs
    if withhold_secrets; then
      printf 'Pod logs and events are in %s\n' "$logs"
    else
      status=1
    fi
  fi
  if [ "$attempted" = true ]; then
    if [ "$keep" = true ] && [ -s "$kubeconfig" ]; then
      mkdir -p "$kept"
      cp "$kubeconfig" "$kept/kubeconfig"
      chmod 600 "$kept/kubeconfig"
      printf 'Kept the cluster. Look around with kubectl --kubeconfig %s, then remove it with k3d cluster delete %s\n' "$kept/kubeconfig" "$cluster"
    else
      k3d cluster delete "$cluster" > /dev/null 2>&1 || printf 'Could not remove the cluster; remove it with k3d cluster delete %s\n' "$cluster" >&2
    fi
  fi
  docker image rm "$khazina_image" "$diwan_image" > /dev/null 2>&1
  rm -rf "$work"
  if [ "$status" -eq 0 ]; then
    printf 'The deploy test passed in %s seconds.\n' "$(( $(date +%s) - started ))"
  else
    printf 'The deploy test failed after %s seconds.\n' "$(( $(date +%s) - started ))" >&2
  fi
  exit "$status"
}

trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

primary() {
  kubectl --namespace fidraq get pods --selector "cnpg.io/cluster=$1,cnpg.io/instanceRole=primary" -o jsonpath='{.items[0].metadata.name}'
}

sql() {
  local pod
  pod=$(primary "$1")
  kubectl --namespace fidraq exec "$pod" --container postgres -- psql -X -q -A -t -v ON_ERROR_STOP=1 -d fidraq -c "$2"
}

s3() {
  kubectl --namespace rustfs exec deploy/rustfs -- sh -c 'curl -fsS --max-time 20 -X "$0" --user "$RUSTFS_ACCESS_KEY:$RUSTFS_SECRET_KEY" --aws-sigv4 aws:amz:us-east-1:s3 "http://127.0.0.1:9000$1"' "$1" "$2"
}

stored() {
  s3 GET "/$bucket?list-type=2&prefix=$1" | grep -o '<Key>[^<]*</Key>' | sed -e 's|^<Key>||' -e 's|</Key>$||'
}

holds() {
  local listing
  listing=$(stored "$1")
  grep -q -- "$2" <<< "$listing"
}

request() {
  local host=$1 path=$2
  shift 2
  curl -sS --max-time 20 --cacert "$work/ca.crt" --connect-to "$host:443:127.0.0.1:$https_port" -o "$work/body" -w '%{http_code}' "$@" "https://$host$path"
}

answers() {
  [ "$(request "$2" "$3")" = "$1" ]
}

expect() {
  local want=$1 host=$2 path=$3 got
  shift 3
  got=$(request "$host" "$path" "$@") || fail "https://$host$path did not answer through the ingress."
  [ "$got" = "$want" ] || fail "https://$host$path answered $got through the ingress, not $want."
}

expect_body() {
  grep -qF -- "$1" "$work/body" || fail "$2"
}

database_ready() {
  kubectl --namespace fidraq wait "clusters.postgresql.cnpg.io/$1" --for=condition=Ready --timeout="$2" > /dev/null || fail "The database $1 was not ready after $2: $(kubectl --namespace fidraq get clusters.postgresql.cnpg.io "$1" -o jsonpath='{.status.phase}: {.status.phaseReason}')"
}

rolled_out() {
  kubectl --namespace "$1" rollout status "$2" --timeout="$3" > /dev/null || fail "$2 in $1 was not running after $3."
}

backed_up() {
  local database=$1 deadline phases
  deadline=$(( $(date +%s) + 300 ))
  while :; do
    phases=$(kubectl --namespace fidraq get backups.postgresql.cnpg.io --selector "cnpg.io/cluster=$database" -o jsonpath='{.items[*].status.phase}')
    case " $phases " in
      *' completed '*) break ;;
      *' failed '*) fail "The first backup of $database failed: $(kubectl --namespace fidraq get backups.postgresql.cnpg.io --selector "cnpg.io/cluster=$database" -o jsonpath='{.items[*].status.error}')" ;;
    esac
    [ "$(date +%s)" -lt "$deadline" ] || fail "The first backup of $database had not finished after 300 seconds."
    sleep 1
  done
  holds "$database/base/" '/backup\.info$' || fail "CloudNativePG says $database is backed up, but the bucket holds no full backup under $database/base/."
}

archiving() {
  [ "$(kubectl --namespace fidraq get clusters.postgresql.cnpg.io "$1" -o jsonpath='{.status.conditions[?(@.type=="ContinuousArchiving")].status}')" = True ]
}

archived() {
  [ "$(sql "$1" "select left(last_archived_wal, 24) >= '$2' from pg_stat_archiver")" = t ]
}

ship_changes() {
  local database=$1 segment
  segment=$(sql "$database" 'select pg_walfile_name(pg_current_wal_lsn())')
  sql "$database" 'select pg_switch_wal()' > /dev/null
  wait_until "Postgres had not copied its changes up to $segment to the bucket" 120 archived "$database" "$segment"
  holds "$database/wals/" "/$segment\.[a-z0-9]*\$" || fail "Postgres says it copied $segment to the bucket, but the bucket does not hold it under $database/wals/."
}

connected() {
  [ "$(sql "$1" "select count(*) > 0 from pg_stat_activity where usename = 'fidraq' and datname = 'fidraq'")" = t ]
}

gone() {
  local answer
  answer=$(kubectl --namespace fidraq get "$1" 2>&1) && return 1
  case "$answer" in
    *NotFound*) return 0 ;;
  esac
  return 1
}

marks() {
  sql "$1" "select coalesce(string_agg(name, ', ' order by name), 'none') from deploy_test.marks"
}

restore_check_state() {
  kubectl --namespace fidraq get job "$1" -o jsonpath='{range .status.conditions[?(@.status=="True")]}{.type}{" "}{end}'
}

if [ -z "$given" ]; then
  say 'Building the khazina and diwan images while the cluster starts'
  background khazina docker build --tag "$khazina_image" "$root/khazina"
  background diwan docker build --tag "$diwan_image" --file "$root/diwan/Dockerfile" --target prod "$root"
else
  docker image tag "$DEPLOY_TEST_KHAZINA_IMAGE" "$khazina_image"
  docker image tag "$DEPLOY_TEST_DIWAN_IMAGE" "$diwan_image"
fi

say "Starting k3s in the throwaway k3d cluster $cluster"
attempted=true
k3d cluster create "$cluster" --image "$k3s_image" --no-lb --kubeconfig-update-default=false --port '127.0.0.1::443@server:0:direct' --port '127.0.0.1::80@server:0:direct' --wait --timeout 180s > "$work/k3d.log" 2>&1 || { tail -n 40 "$work/k3d.log" >&2; fail 'k3d could not start the cluster.'; }
k3d kubeconfig get "$cluster" > "$kubeconfig"
chmod 600 "$kubeconfig"
https_port=$(docker port "$node" 443/tcp | sed -n '1s/.*://p')
http_port=$(docker port "$node" 80/tcp | sed -n '1s/.*://p')
[ -n "$https_port" ] && [ -n "$http_port" ] || fail "Docker did not publish the cluster's ports 80 and 443."

say 'Installing cert-manager, CloudNativePG and RustFS'
background cert_manager helm install cert-manager cert-manager --repo https://charts.jetstack.io --version "$cert_manager_version" --namespace cert-manager --create-namespace --set crds.enabled=true --wait --timeout 5m
background cloudnative_pg helm install cnpg cloudnative-pg --repo https://cloudnative-pg.github.io/charts --version "$cloudnative_pg_version" --namespace cnpg-system --create-namespace --wait --timeout 5m

kubectl create namespace rustfs > /dev/null
kubectl create namespace fidraq > /dev/null
access_key=$(openssl rand -hex 10)
secret_key=$(openssl rand -hex 20)
kubectl --namespace rustfs create secret generic rustfs --from-literal=ACCESS_KEY_ID="$access_key" --from-literal=ACCESS_SECRET_KEY="$secret_key" > /dev/null
kubectl --namespace fidraq create secret generic fidraq-backups --from-literal=ACCESS_KEY_ID="$access_key" --from-literal=ACCESS_SECRET_KEY="$secret_key" > /dev/null
kubectl --namespace fidraq create secret generic fidraq --from-literal=ENCRYPTION_KEY="$(openssl rand -base64 32)" --from-literal=SMTP_PASSWORD="$(openssl rand -hex 16)" > /dev/null
unset access_key secret_key
kubectl --namespace rustfs apply --filename "$here/rustfs.yaml" > /dev/null

join cert_manager 'Helm could not install cert-manager.'
join cloudnative_pg 'Helm could not install CloudNativePG.'
helm install plugin-barman-cloud plugin-barman-cloud --repo https://cloudnative-pg.github.io/charts --version "$barman_cloud_version" --namespace cnpg-system --wait --timeout 5m > "$work/barman_cloud.log" 2>&1 || { tail -n 40 "$work/barman_cloud.log" >&2; fail 'Helm could not install the Barman Cloud plugin.'; }
kubectl apply --filename "$here/issuer.yaml" > /dev/null
kubectl wait clusterissuer/deploy-test --for=condition=Ready --timeout=120s > /dev/null || fail 'cert-manager had not made the test certificate authority after 120 seconds.'

rolled_out rustfs deployment/rustfs 180s
s3 PUT "/$bucket"
kubectl wait --for=create customresourcedefinition/middlewares.traefik.io --timeout=180s > /dev/null || fail 'k3s had not installed Traefik after 180 seconds.'
kubectl wait --for=condition=Established customresourcedefinition/middlewares.traefik.io --timeout=60s > /dev/null
kubectl --namespace kube-system wait --for=create deployment/traefik --timeout=180s > /dev/null || fail 'k3s had not installed Traefik after 180 seconds.'
rolled_out kube-system deployment/traefik 180s

if [ -z "$given" ]; then
  say 'Waiting for the images'
  join khazina 'Docker could not build the khazina image.'
  join diwan 'Docker could not build the diwan image.'
fi
say 'Loading the images into the cluster'
k3d image import "$khazina_image" "$diwan_image" --cluster "$cluster" > "$work/import.log" 2>&1 || { tail -n 40 "$work/import.log" >&2; fail 'k3d could not load the images into the cluster.'; }

say 'Installing the Fidraq chart'
helm install fidraq "$chart" --namespace fidraq --values "$here/values.yaml" --set "image.tag=$cluster" > /dev/null
database_ready fidraq-db 420s
[ "$(kubectl --namespace fidraq get clusters.postgresql.cnpg.io fidraq-db -o jsonpath='{.status.readyInstances}')" = 2 ] || fail 'The database fidraq-db should run two Postgres pods.'
rolled_out fidraq deployment/fidraq-khazina 300s
rolled_out fidraq deployment/fidraq-diwan 300s
kubectl --namespace fidraq wait certificate/fidraq-tls --for=condition=Ready --timeout=120s > /dev/null || fail 'cert-manager had not made the certificate fidraq-tls after 120 seconds.'
kubectl --namespace fidraq get secret fidraq-tls -o go-template='{{index .data "ca.crt" | base64decode}}' > "$work/ca.crt"

say 'Asking the dashboard, the API and the checkout through the ingress'
wait_until "https://$api/health did not answer 200 through the ingress" 120 answers 200 "$api" /health
wait_until "https://$dashboard/ did not answer 200 through the ingress" 120 answers 200 "$dashboard" /
wait_until "https://$checkout/assets/v1/fidraq.js did not answer 200 through the ingress" 120 answers 200 "$checkout" /assets/v1/fidraq.js
expect 200 "$api" /health
expect 401 "$api" /v1/paymentIntents
expect_body API_KEY_REQUIRED 'The API address did not answer as the payments API.'
expect 404 "$api" /assets/v1/fidraq.js
expect 200 "$dashboard" /
expect_body '<div id="root">' 'The dashboard address did not serve the dashboard page.'
expect 200 "$dashboard" /config.js
expect_body "https://$checkout" 'The dashboard does not know the checkout address.'
expect 401 "$dashboard" /api/fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace --header 'Content-Type: application/json' --data '{}'
expect_body SIGN_IN_AGAIN 'The dashboard did not reach the API behind it.'
expect 200 "$checkout" /assets/v1/fidraq.js
expect 404 "$checkout" /c/cs_test_nothing
expect 404 "$checkout" /v1/paymentIntents
for host in "$dashboard" "$api" "$checkout"; do
  moved=$(curl -sS --max-time 20 --connect-to "$host:80:127.0.0.1:$http_port" -o /dev/null -w '%{http_code} %{redirect_url}' "http://$host/") || fail "http://$host/ did not answer through the ingress."
  [ "$moved" = "301 https://$host/" ] || fail "http://$host/ should send visitors to https://$host/, but answered $moved."
done

say 'Waiting for the first backup to reach RustFS'
backed_up fidraq-db
wait_until 'Postgres was not copying its changes to the bucket' 120 archiving fidraq-db

say 'Writing rows before and after a moment to restore to'
sql fidraq-db 'create schema deploy_test' > /dev/null
sql fidraq-db 'create table deploy_test.marks (name text primary key)' > /dev/null
sql fidraq-db "insert into deploy_test.marks values ('before')" > /dev/null
moment=$(sql fidraq-db "select to_char(clock_timestamp() at time zone 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS.US\"Z\"')")
sql fidraq-db "insert into deploy_test.marks values ('after')" > /dev/null
ship_changes fidraq-db

say 'Running the restore check the chart installs'
kubectl --namespace fidraq create job --from=cronjob/fidraq-restore-check deploy-test-restore-check > /dev/null
deadline=$(( $(date +%s) + 600 ))
while :; do
  state=$(restore_check_state deploy-test-restore-check)
  case " $state " in
    *' Complete '*|*' Failed '*) break ;;
  esac
  [ "$(date +%s)" -lt "$deadline" ] || { state=late; break; }
  sleep 1
done
kubectl --namespace fidraq logs job/deploy-test-restore-check 2>&1 | sed 's/^/    /'
case " $state " in
  *' Complete '*) ;;
  *' Failed '*) fail 'The restore check failed.' ;;
  *) fail 'The restore check had not finished after 600 seconds.' ;;
esac
wait_until 'The restore check left its throwaway database fidraq-db-restore-check behind' 60 gone clusters.postgresql.cnpg.io/fidraq-db-restore-check

policy_test="$root/deploy/helm/tests/restore-check-policy.sh"
if [ -f "$policy_test" ]; then
  say "Trying to get other databases past the restore check's admission policy"
  mkdir "$work/bin"
  for tool in kubectl helm; do
    printf '#!/bin/sh\nexec "%s" --kubeconfig "%s" "$@"\n' "$(type -P "$tool")" "$kubeconfig" > "$work/bin/$tool"
    chmod +x "$work/bin/$tool"
  done
  PATH="$work/bin:$PATH" sh "$policy_test" || fail "The restore check's admission policy test failed."
else
  say 'Skipping the admission policy test: deploy/helm/tests/restore-check-policy.sh is not in this checkout'
fi

say "Restoring into the new database fidraq-db-2, up to $moment"
helm upgrade fidraq "$chart" --namespace fidraq --values "$here/values.yaml" --set "image.tag=$cluster" --set postgres.name=fidraq-db-2 --set postgres.restore.from=fidraq-db --set-string "postgres.restore.to=$moment" > /dev/null
database_ready fidraq-db-2 600s
rolled_out fidraq deployment/fidraq-khazina 600s
restored=$(marks fidraq-db-2)
[ "$restored" = before ] || fail "The restored database should hold the row written before $moment and not the one after it, but it holds: $restored."
untouched=$(marks fidraq-db)
[ "$untouched" = 'after, before' ] || fail "The restore must never change the database it restores from, but fidraq-db now holds: $untouched."
[ "$(kubectl --namespace fidraq get deployment fidraq-khazina -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="DATABASE_URL")].valueFrom.secretKeyRef.name}')" = fidraq-db-2-app ] || fail 'The API should read its database address from fidraq-db-2-app after the restore.'
wait_until 'The API had not connected to the restored database' 60 connected fidraq-db-2
expect 200 "$api" /health
expect 200 "$dashboard" /
expect 401 "$api" /v1/paymentIntents

say 'Waiting for the restored database to back up under its own name'
backed_up fidraq-db-2
wait_until 'The restored database was not copying its changes to the bucket' 120 archiving fidraq-db-2
sql fidraq-db-2 "insert into deploy_test.marks values ('restored')" > /dev/null
ship_changes fidraq-db-2
holds fidraq-db/base/ '/backup\.info$' || fail 'The backups of fidraq-db are gone from the bucket after the restore.'
