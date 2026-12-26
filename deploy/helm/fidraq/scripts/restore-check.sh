set -eu

started=$(date -u +%s)
created=false
kubectl=/work/kubectl
clusters=clusters.postgresql.cnpg.io

say() {
  printf '%s\n' "$*"
}

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

run() {
  "$@" &
  wait "$!"
}

finish() {
  status=$?
  trap - EXIT
  trap '' TERM INT
  if [ "$created" = true ]; then
    if "$kubectl" delete "$clusters" "$RESTORE" --ignore-not-found --timeout=5m; then
      say "Removed the throwaway database $RESTORE."
    else
      printf 'Could not remove the throwaway database %s; remove it with kubectl -n %s delete %s %s\n' "$RESTORE" "$NAMESPACE" "$clusters" "$RESTORE" >&2
      status=1
    fi
  fi
  if [ "$status" -eq 0 ]; then
    say "The restore check passed in $(( $(date -u +%s) - started )) seconds."
  else
    printf 'The restore check failed after %s seconds.\n' "$(( $(date -u +%s) - started ))" >&2
  fi
  exit "$status"
}

trap finish EXIT
trap 'exit 143' TERM INT

cp /opt/kubectl/bin/kubectl "$kubectl"

say "Restoring the newest backup of $SOURCE, with every change after it, into the throwaway database $RESTORE."
owner="{\"metadata\":{\"ownerReferences\":[{\"apiVersion\":\"batch/v1\",\"kind\":\"Job\",\"name\":\"$JOB_NAME\",\"uid\":\"$JOB_UID\"}]}}"
"$kubectl" patch --local -f /config/cluster.yaml --type merge -p "$owner" -o yaml > /work/cluster.yaml
if "$kubectl" get "$clusters" "$RESTORE" > /dev/null 2>&1; then
  fail "The throwaway database $RESTORE is already there: another restore check is running, or one was stopped before it could clean up. Wait for it, or remove it with kubectl -n $NAMESPACE delete $clusters $RESTORE"
fi
"$kubectl" create -f /work/cluster.yaml
created=true

if ! run "$kubectl" wait "$clusters/$RESTORE" --for=condition=Ready --timeout="$READY_TIMEOUT"; then
  fail "The throwaway database was not ready after $READY_TIMEOUT. Its last state: $("$kubectl" get "$clusters" "$RESTORE" -o jsonpath='{.status.phase}: {.status.phaseReason}')"
fi
say "The restore finished after $(( $(date -u +%s) - started )) seconds."

"$kubectl" get secret "$RESTORE-ca" -o go-template='{{index .data "ca.crt" | base64decode}}' > /work/ca.crt
PGUSER=$("$kubectl" get secret "$RESTORE-app" -o go-template='{{.data.username | base64decode}}')
PGPASSWORD=$("$kubectl" get secret "$RESTORE-app" -o go-template='{{.data.password | base64decode}}')
PGHOST="$RESTORE-rw.$NAMESPACE.svc"
PGDATABASE=fidraq
PGSSLMODE=verify-full
PGSSLROOTCERT=/work/ca.crt
PGCONNECT_TIMEOUT=10
PGTZ=UTC
export PGUSER PGPASSWORD PGHOST PGDATABASE PGSSLMODE PGSSLROOTCERT PGCONNECT_TIMEOUT PGTZ

q() {
  psql -X -q -A -t -v ON_ERROR_STOP=1 -c "$1"
}

tries=0
until q 'select 1' > /dev/null; do
  tries=$((tries + 1))
  [ "$tries" -lt 30 ] || fail "Could not sign in to the throwaway database at $PGHOST for 2.5 minutes after it was ready."
  run sleep 5
done

for table in identity.schema_migrations identity.users payments.schema_migrations payments.payment_intents river.river_job; do
  [ "$(q "select to_regclass('$table') is not null")" = t ] || fail "The restored database has no table $table, so the backup does not hold Fidraq's data."
done

for schema in identity payments; do
  version=$(q "select version from $schema.schema_migrations where not dirty")
  [ -n "$version" ] || fail "The $schema schema in the restored database has no finished migration, so the backup caught it half way or empty."
  say "The $schema schema is at migration $version."
done

users=$(q 'select count(*) from identity.users')
payments=$(q 'select count(*) from payments.payment_intents')
say "The restored database has $users users and $payments payments."

newest=$(q "select coalesce(max(created_at)::text, 'never') from river.river_job")
fresh=$(q "select coalesce(max(created_at) >= to_timestamp($started) - interval '$MAX_DATA_AGE', false) from river.river_job")
say "Its newest background job was made at $newest."
[ "$fresh" = t ] || fail "The API makes a background job every minute and Postgres sends its changes to the bucket at least once every $WAL_EVERY, but the newest job in the restored database was made at $newest, more than $MAX_DATA_AGE before this check began at $(date -u -d "@$started" '+%Y-%m-%d %H:%M:%S+00'). The backups are missing recent changes: check that $SOURCE still sends its changes to the bucket."
