#!/usr/bin/env bash
# Applies the examples of the docs on a new cluster. Kubernetes checks every
# RupturaInstance of every page; those under Connect and Configure are really
# applied and must reach Running with their setting in the engine.
set -euo pipefail

# shellcheck source=scripts/lib/docs-guide.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/docs-guide.sh"

# What each example must change in the Deployment of the engine, or in another
# object. An example without a line here fails the test.
declare -A effect=(
  [configure.scope.1]='RUPTURA_AUDIT_SCOPE|ruptura.io/enabled'
  [configure.input-profile.1]='minimal'
  [configure.sensitivity.1]='shop=512Mi|512Mi'
  [configure.horizon.1]='"value": "1h"'
  [configure.slo-target.1]='99\.5'
  [configure.storage.1]='persistentVolumeClaim'
  [configure.storage.2]='emptyDir'
  [configure.resources.1]='"memory": "1Gi"'
  [configure.security.1]='ruptura-key'
  [configure.logs.1]='"value": "fr"'
  [connect.prometheus.1]='http://prometheus-server.monitoring.svc'
  [connect.prometheus.2]='https://prometheus.example.com:9090'
  [connect.prometheus.3]='https://prometheus.example.com:9090'
  [connect.otlp.1]='(?i)otlp'
)

certificate() {
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=ruptura.ruptura.svc" \
    -addext "subjectAltName=DNS:ruptura.ruptura.svc" -keyout tls.key -out tls.crt 2>/dev/null
  cp tls.crt ca.crt
}

check_schema() {
  local file namespace
  for file in instances/*.yaml; do
    namespace="$(kubectl create --dry-run=client -f "$file" -o json | jq -r '.. | objects | select(.kind? == "RupturaInstance") | .metadata.namespace')"
    kubectl create namespace "$namespace" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
    kubectl apply --dry-run=server -f "$file" || fail "Kubernetes refuses $file"
  done
  echo "PASS: every RupturaInstance of the docs is accepted"
}

apply_example() {
  local name="$1"
  [[ -n "${effect[$name]:-}" ]] || fail "$name: say in this script what it must change"
  note "$name"
  kubectl apply -f "instances/$name.yaml"
  wait_running
  kubectl -n ruptura get deploy/ruptura -o json > deployment.json
  grep -Pq -- "${effect[$name]}" deployment.json || { cat deployment.json; fail "$name: no \"${effect[$name]}\" in the engine"; }
  echo "PASS: $name runs, with \"${effect[$name]}\""
}

cd "$work"
step get-started.md "2. Install Prometheus"
step get-started.md "3. Install Ruptura"
"$repo_root/scripts/doc_blocks.py" instances instances >/dev/null
check_schema

# The references come first, as the pages say.
certificate
export PROMETHEUS_PASSWORD=example PROMETHEUS_TOKEN=example
step configure/scope.md "Complete example"
[[ "$(kubectl get namespace shop -o jsonpath='{.metadata.labels.ruptura\.io/enabled}')" == true ]] || fail "the namespace has no label"
step configure/security.md "The API key"
step connect/otlp.md "Turn on TLS"
step connect/prometheus.md "Complete example: private authority and password"
step connect/prometheus.md "Complete example: token"

for file in instances/configure.*.yaml instances/connect.*.yaml; do
  apply_example "$(basename "$file" .yaml)"
done

kubectl apply -f instances/get-started.1.yaml
note "commands of the pages"
expect connect/prometheus.md "Find the address" '"status":"success"'
step configure/logs.md "Logs"
step configure/logs.md "logging.level"
expect configure/resources.md "How much does it use?" '"status":"success"'
expect configure/slo-target.md "What it needs" '"status":"success"'
kubectl apply -f instances/configure.security.1.yaml
wait_running
step configure/security.md "Complete example: your own API key"

step reliability-audit.md "Language" 's/<instance namespace>/ruptura/; s/<name>/ruptura/'
wait_running
kubectl -n shop create deployment api --image=registry.k8s.io/pause:3.10
step reliability-audit.md "Acknowledge an entry"
step install.md "Upgrading to 1.6.2" 's/<instance namespace>/ruptura/; s/<name>/ruptura/'
wait_running

# On a cluster that is not OpenShift the plugin is accepted and does nothing.
kubectl apply -f instances/console-plugin.1.yaml
kubectl -n ruptura-system wait rupturainstance/ruptura --for=jsonpath='{.status.phase}'=Running --timeout=5m
kubectl apply -f instances/mcp.1.yaml
timeout 300 bash -c 'until kubectl -n ruptura-system get deploy/ruptura-mcp >/dev/null 2>&1; do sleep 2; done'
kubectl -n ruptura-system rollout status deploy/ruptura-mcp --timeout=5m
[[ -n "$(step mcp.md "Turn it on with the operator")" ]] || fail "mcp.md: no token"
kubectl -n ruptura-system patch rupturainstance ruptura --type merge -p '{"spec":{"output":{"mcp":{"enabled":false}}}}'
timeout 300 bash -c 'while kubectl -n ruptura-system get deploy/ruptura-mcp secret/ruptura-mcp-token 2>/dev/null | grep -q mcp; do sleep 2; done'
# The operator would remove the server that this section deploys by hand.
kubectl -n ruptura-system scale deploy/ruptura-operator --replicas=0
step mcp.md "Run it in the cluster without the operator"
commands mcp.md "Run it in the cluster without the operator" yaml | kubectl apply -f -
kubectl -n ruptura-system rollout status deploy/ruptura-mcp --timeout=5m
(timeout 10 bash -c "$(commands mcp.md "Run it on your desktop")" || true) > forward
grep -q 'Forwarding from' forward || fail "mcp.md: no port-forward"
kubectl -n ruptura patch rupturainstance ruptura --type merge -p '{"metadata":{"finalizers":["ruptura.io/left-behind"]}}'
kubectl -n ruptura delete rupturainstance ruptura --wait=false
step install.md "Instance stuck in Terminating" 's/<namespace>/ruptura/; s/<name>/ruptura/'
kubectl -n ruptura wait --for=delete rupturainstance/ruptura --timeout=60s
note "all passed"
