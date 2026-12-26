set -eu

chart=$(cd "$(dirname "$0")/../fidraq" && pwd)
namespace=${NAMESPACE:-fidraq-policy-test}
work=$(mktemp -d -t fidraq-policy.XXXXXX)
account="system:serviceaccount:$namespace:fidraq-restore-check"

finish() {
  status=$?
  trap - EXIT
  kubectl delete --namespace "$namespace" -f "$work/policy.yaml" --ignore-not-found > /dev/null 2>&1 || true
  kubectl delete namespace "$namespace" --ignore-not-found --wait=false > /dev/null 2>&1 || true
  rm -rf "$work"
  exit "$status"
}
trap finish EXIT

helm template fidraq "$chart" --namespace "$namespace" --kube-version 1.36.0 \
  --set secrets.existingSecret=fidraq --set smtp.from='Fidraq <no-reply@example.com>' \
  --set backups.destination=s3://fidraq-backups/ --set backups.endpoint=https://s3.eu-central-1.amazonaws.com --set backups.credentialsSecret=fidraq-backups \
  --set backups.restoreCheck.enabled=true --show-only templates/restore-check.yaml > "$work/all.yaml"
awk 'BEGIN { RS = "---\n"; ORS = "---\n" } /\nkind: (ServiceAccount|Role|RoleBinding|ValidatingAdmissionPolicy|ValidatingAdmissionPolicyBinding)\n/' "$work/all.yaml" > "$work/policy.yaml"
awk '/^  cluster.yaml: [|]$/ { inside = 1; next } inside && !/^    / { inside = 0 } inside { print substr($0, 5) }' "$work/all.yaml" > "$work/cluster.yaml"
grep -q '^kind: Cluster$' "$work/cluster.yaml" || { echo "found no Cluster under cluster.yaml in the restore check's ConfigMap" >&2; exit 1; }

kubectl create namespace "$namespace" > /dev/null
kubectl apply --namespace "$namespace" -f "$work/policy.yaml" > /dev/null

try() {
  kubectl create --namespace "$namespace" --as "$account" --dry-run=server -f "$1" 2>&1
}

patched() {
  kubectl patch --local -f "$work/cluster.yaml" --type "$1" -p "$2" -o yaml > "$work/try.yaml"
}

patched merge '{"spec":{"env":[{"name":"PROBE","value":"1"}]}}'
tries=0
until try "$work/try.yaml" | grep -q 'ValidatingAdmissionPolicy'; do
  tries=$((tries + 1))
  [ "$tries" -lt 30 ] || { echo "the restore check's admission policy did not start refusing within a minute: $(try "$work/try.yaml")" >&2; exit 1; }
  sleep 2
done

out=$(try "$work/cluster.yaml") || { echo "the admission policy refused the restore check's own throwaway database: $out" >&2; exit 1; }

count=0
refused() {
  count=$((count + 1))
  what=$1
  want=$2
  patched "$3" "$4"
  if out=$(try "$work/try.yaml"); then
    echo "the admission policy let the restore check make a database with $what" >&2; exit 1
  fi
  case "$out" in
    *"$want"*) ;;
    *) echo "a database with $what was refused without saying \"$want\": $out" >&2; exit 1 ;;
  esac
}

refused "another name" "may only make the throwaway database" merge '{"metadata":{"name":"fidraq-db-other"}}'
refused "a pod patch annotation" "may not put annotations or finalizers" merge '{"metadata":{"annotations":{"cnpg.io/podPatch":"[]"}}}'
refused "validation turned off" "may not put annotations or finalizers" merge '{"metadata":{"annotations":{"cnpg.io/validation":"disabled"}}}'
refused "a finalizer" "may not put annotations or finalizers" merge '{"metadata":{"finalizers":["example.com/keep"]}}'
refused "another image" "from the image the live database runs" merge '{"spec":{"imageName":"example.com/postgres:19"}}'
refused "two pods" "may only make one Postgres pod" merge '{"spec":{"instances":2}}'
refused "an empty database" "restored from the backups" json '[{"op":"replace","path":"/spec/bootstrap","value":{"initdb":{"database":"fidraq","owner":"fidraq"}}}]'
refused "the superuser as its owner" "restored from the backups" merge '{"spec":{"bootstrap":{"recovery":{"owner":"postgres"}}}}'
refused "its own owner secret" "restored from the backups" merge '{"spec":{"bootstrap":{"recovery":{"secret":{"name":"fidraq"}}}}}'
refused "a backup plugin" "backs up or archives" merge '{"spec":{"plugins":[{"name":"barman-cloud.cloudnative-pg.io","isWALArchiver":true,"parameters":{"barmanObjectName":"fidraq-backups"}}]}}'
refused "an archiving source" "through the backup plugin" json '[{"op":"add","path":"/spec/externalClusters/0/plugin/isWALArchiver","value":true}]'
refused "a password for its source" "through the backup plugin" json '[{"op":"add","path":"/spec/externalClusters/0/password","value":{"name":"fidraq","key":"ENCRYPTION_KEY"}}]'
refused "another object store" "through the backup plugin" json '[{"op":"replace","path":"/spec/externalClusters/0/plugin/parameters/barmanObjectName","value":"other"}]'
refused "a second source" "through the backup plugin" json '[{"op":"add","path":"/spec/externalClusters/-","value":{"name":"live","connectionParameters":{"host":"fidraq-db-rw"}}}]'
refused "a secret in its environment" "secrets, environment variables, volumes" merge '{"spec":{"env":[{"name":"KEY","valueFrom":{"secretKeyRef":{"name":"fidraq","key":"ENCRYPTION_KEY"}}}]}}'
refused "a secret as its environment" "secrets, environment variables, volumes" merge '{"spec":{"envFrom":[{"secretRef":{"name":"fidraq"}}]}}'
refused "a secret as a volume" "secrets, environment variables, volumes" merge '{"spec":{"projectedVolumeTemplate":{"sources":[{"secret":{"name":"fidraq"}}]}}}'
refused "a PodMonitor" "secrets, environment variables, volumes" merge '{"spec":{"monitoring":{"enablePodMonitor":true}}}'
refused "superuser access" "secrets, environment variables, volumes" merge '{"spec":{"enableSuperuserAccess":true}}'
refused "managed roles" "secrets, environment variables, volumes" merge '{"spec":{"managed":{"roles":[{"name":"probe","login":true,"superuser":true}]}}}'
refused "another service account" "service account, security settings" merge '{"spec":{"serviceAccountName":"default"}}'
refused "its own security settings" "service account, security settings" merge '{"spec":{"securityContext":{"privileged":true}}}'
refused "its own sign-in rules" "who can sign in" merge '{"spec":{"postgresql":{"pg_hba":["host all all all trust"]}}}'
refused "extra libraries" "who can sign in" merge '{"spec":{"postgresql":{"shared_preload_libraries":["auto_explain"]}}}'

echo "The restore check's admission policy lets its own throwaway database through and refuses $count others."
