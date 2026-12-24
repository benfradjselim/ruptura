#!/usr/bin/env bash
# Causes the faults of the Troubleshoot pages on a new cluster, runs the
# commands of the pages, and checks that they show the cause the page gives.
set -euo pipefail

# shellcheck source=scripts/lib/docs-guide.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/docs-guide.sh"

# mock stands for a Prometheus and an Alertmanager that refuse the engine: 401 on
# port 80, 404 on a wrong path, TLS with its own authority on 443, no answer on
# 81. Nothing runs behind the Service "stopped".
create_mock() {
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=mock.mocks.svc" -addext "subjectAltName=DNS:mock.mocks.svc" \
    -keyout "$work/tls.key" -out "$work/tls.crt" 2>/dev/null
  kubectl create namespace mocks
  kubectl -n mocks create secret tls mock --cert="$work/tls.crt" --key="$work/tls.key"
  kubectl apply -f - <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata: {name: mock, namespace: mocks}
spec:
  selector: {matchLabels: {app: mock}}
  template:
    metadata: {labels: {app: mock}}
    spec:
      volumes: [{name: tls, secret: {secretName: mock}}]
      containers:
        - name: mock
          image: docker.io/library/python:3.13-alpine
          volumeMounts: [{name: tls, mountPath: /tls}]
          command: ["python3", "-c"]
          args:
            - |
              import http.server, socket, ssl, threading
              class Refuse(http.server.BaseHTTPRequestHandler):
                  def do_GET(self):
                      self.rfile.read(int(self.headers.get("Content-Length", 0)))
                      self.send_response(404 if self.path.startswith("/missing") else 401)
                      self.send_header("Content-Length", "0")
                      self.end_headers()
                  do_POST = do_GET
              silent = socket.create_server(("", 8081), backlog=100)
              plain = http.server.ThreadingHTTPServer(("", 8080), Refuse)
              secure = http.server.ThreadingHTTPServer(("", 8443), Refuse)
              context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
              context.load_cert_chain("/tls/tls.crt", "/tls/tls.key")
              secure.socket = context.wrap_socket(secure.socket, server_side=True)
              threading.Thread(target=plain.serve_forever).start()
              secure.serve_forever()
---
apiVersion: v1
kind: Service
metadata: {name: mock, namespace: mocks}
spec:
  selector: {app: mock}
  ports: [{name: http, port: 80, targetPort: 8080}, {name: https, port: 443, targetPort: 8443}, {name: silent, port: 81, targetPort: 8081}]
---
apiVersion: v1
kind: Service
metadata: {name: stopped, namespace: mocks}
spec: {selector: {app: stopped}, ports: [{port: 80}]}
---
apiVersion: v1
kind: Service
metadata: {name: other-name, namespace: mocks}
spec: {type: ExternalName, externalName: kubernetes.default.svc.cluster.local}
YAML
  kubectl -n mocks rollout status deploy/mock --timeout=5m
}

set_prometheus() {
  set_spec "{\"input\":{\"prometheus\":{\"url\":\"$1\"}}}"
  wait_running
}

# wrong_prometheus gives an address that fails and reads the cause in the page.
wrong_prometheus() {
  grep -qF "$2" "$docs/troubleshoot/prometheus.md" || fail "prometheus.md does not list \"$2\""
  set_prometheus "$1"
  expect troubleshoot/prometheus.md "Command to run" "unreachable.*$2"
}

test_prometheus() {
  set_spec '{"input":null}'
  wait_running
  [[ -z "$(step troubleshoot/no-forecast.md "No Prometheus address" 2>/dev/null)" ]] || fail "an address is shown"
  step troubleshoot/prometheus.md "Command to run"
  wrong_prometheus http://prometheus.nowhere.svc "no such host"
  expect troubleshoot/no-forecast.md "Prometheus does not answer" unreachable
  wrong_prometheus http://stopped.mocks.svc "connection refused"
  wrong_prometheus http://mock.mocks.svc:81 "context deadline exceeded"
  wrong_prometheus http://mock.mocks.svc/missing "404"
  wrong_prometheus http://mock.mocks.svc "401"
  wrong_prometheus https://mock.mocks.svc "certificate signed by unknown authority"
  wrong_prometheus https://other-name.mocks.svc "certificate is valid for"
  ! kubectl -n ruptura patch rupturainstance ruptura --type merge \
    -p '{"spec":{"input":{"prometheus":{"url":"prometheus:9090"}}}}' 2> "$work/refused" || fail "an address without a scheme is accepted"
  grep -qF "should match '^https?://.+'" "$work/refused" || fail "the refusal does not match the page"
  set_spec '{"input":{"prometheus":{"url":"http://mock.mocks.svc","authorization":{"bearerToken":{"secretKeyRef":{"name":"missing","key":"token"}}}}}}'
  expect troubleshoot/prometheus.md "The instance is Failed or Degraded" '(Failed|Degraded): .*Secret missing'
  set_spec '{"input":{"prometheus":{"authorization":null}}}'
  step get-started.md "2. Install Prometheus"
  step troubleshoot/prometheus.md "Correct the address"
  wait_running
  expect troubleshoot/prometheus.md "Check the address from inside the cluster" '"status":"success"'
  expect troubleshoot/no-forecast.md "Prometheus does not answer" "Prometheus answers"
}

test_no_forecast() {
  kubectl create namespace shop
  kubectl -n shop create deployment free --image=registry.k8s.io/pause:3.10
  step troubleshoot/no-forecast.md "The engine has less than 10 minutes of measures"
  expect troubleshoot/no-forecast.md "Command to run" 'unprotected.*shop' 600
  set_spec '{"level":{"selector":{"matchLabels":{"team":"shop"}}}}'
  expect troubleshoot/no-forecast.md "A filter hides the workload" '"team":"shop"'
  set_spec '{"level":null}'
  wait_running
}

test_no_report() {
  set_spec '{"level":{"scope":"workload"}}'
  wait_running
  expect troubleshoot/no-report.md "Command to run" "No audit report at workload scope. Set scope to namespace, node or cluster."
  expect troubleshoot/no-report.md "The scope has no report" "patched"
  [[ "$(kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.spec.level.scope}')" == cluster ]] || fail "the scope is not cluster"
  wait_running
  expect troubleshoot/no-report.md "Command to run" "^# " 1200
  expect troubleshoot/no-report.md "The first pass is not finished" .
  step troubleshoot/no-report.md "The report exists but has no content"
}

set_alertmanager() {
  set_spec "{\"alerting\":{\"channels\":[{\"name\":\"team\",\"alertmanager\":{\"url\":\"$1\"}}]}}"
  wait_running
}

test_no_alert() {
  expect troubleshoot/no-alert.md "Command to run" "no line about alerts"
  kubectl -n shop create deployment broken --image=busybox:1.36 -- sh -c 'exit 1'
  set_alertmanager http://alertmanager.nowhere.svc:9093
  expect troubleshoot/no-alert.md "Command to run" "alert delivery failed.*no such host" 900
  set_alertmanager http://mock.mocks.svc
  expect troubleshoot/no-alert.md "Command to run" "alert delivery failed.*status 401" 900
  expect troubleshoot/no-alert.md "Command to run" "shop/Deployment/broken" 60
  set_spec '{"alerting":null}'
}

test_plugin() {
  local resources
  resources="$(kubectl api-resources --api-group=route.openshift.io -o name)"
  [[ -z "$resources" ]] || fail "this cluster has Routes"
  step troubleshoot/openshift-plugin.md "Command to run"
  step troubleshoot/openshift-plugin.md "The plugin is not enabled in the instance"
  wait_running
  expect troubleshoot/openshift-plugin.md "Command to run" '"enabled":true'
  if kubectl -n ruptura get deploy/ruptura-console-plugin 2>/dev/null; then fail "the plugin is deployed out of OpenShift"; fi
  step troubleshoot/openshift-plugin.md "The cluster is not OpenShift"
  set_spec '{"output":null}'
}

# pod_error applies a spec that cannot start and reads the cause in the page.
pod_error() {
  local spec="$1" listed="$2" pattern="${3:-$2}"
  grep -qF "$listed" "$docs/troubleshoot/pod-error.md" || fail "pod-error.md does not list \"$listed\""
  new_instance "$spec"
  expect troubleshoot/pod-error.md "Command to run" "$pattern" 300
}

# new_instance replaces the instance with one that has only this spec.
new_instance() {
  local spec="$1"
  kubectl -n ruptura delete rupturainstance ruptura --ignore-not-found --timeout=60s
  timeout 180 bash -c "while [[ -n \"\$(kubectl -n ruptura get pods -o name)\" ]]; do sleep 2; done" || fail "the pods stay"
  kubectl -n ruptura delete pvc ruptura-data --ignore-not-found --timeout=120s
  jq -n --argjson spec "$spec" '{apiVersion: "ruptura.io/v1alpha1", kind: "RupturaInstance", metadata: {name: "ruptura", namespace: "ruptura"}, spec: $spec}' |
    kubectl apply -f -
}

# api_status fails when a call without key does not get this HTTP status within
# a minute: the operator may roll the engine once more after a restart.
api_status() {
  local want="$1" got="" forward end=$((SECONDS + 60))
  while ((SECONDS < end)); do
    kubectl -n ruptura port-forward svc/ruptura 18090:8080 >/dev/null 2>&1 &
    forward=$!
    sleep 3
    got="$(curl -s -o /dev/null -w '%{http_code}' http://localhost:18090/api/v2/failures || true)"
    kill "$forward" 2>/dev/null || true
    [[ "$got" == "$want" ]] && { echo "PASS: the API answers $want"; return; }
    sleep 5
  done
  fail "the API answers $got, not $want"
}

test_pod_error() {
  local answer
  pod_error '{"image":"docker.io/selimbf/ruptura:no-such-version"}' ImagePullBackOff "engine container (ErrImagePull|ImagePullBackOff)"
  expect troubleshoot/pod-error.md "What Kubernetes says" "no-such-version"
  new_instance '{"apiKeyRef":"no-such-secret"}'
  expect troubleshoot/pod-error.md "Command to run" "^Running" 300
  expect troubleshoot/pod-error.md "The pod runs but the API answers 503" "RUPTURA_API_KEY is not configured" 120
  answer="$(grep -F RUPTURA_API_KEY "$work/output")"
  grep -qF "$answer" "$docs/troubleshoot/pod-error.md" || fail "the answer differs from the page: $answer"
  api_status 503
  kubectl -n ruptura create secret generic no-such-secret --from-literal=api-key=doc-test-key
  step troubleshoot/pod-error.md "Restart the engine after creating its key"
  api_status 401
  pod_error '{"resources":{"requests":{"cpu":"500","memory":"128Mi"},"limits":{"cpu":"500","memory":"512Mi"}}}' "Insufficient cpu" \
    "engine pod cannot be scheduled: .*Insufficient cpu"
  pod_error '{"resources":{"requests":{"cpu":"100m","memory":"12Mi"},"limits":{"cpu":"1","memory":"12Mi"}}}' "engine container OOMKilled" \
    "engine container (OOMKilled|CrashLoopBackOff)"
  pod_error '{"storage":{"storageClassName":"no-such-class"}}' "unbound immediate PersistentVolumeClaims" \
    "engine pod cannot be scheduled: .*unbound immediate PersistentVolumeClaims"
  kubectl -n ruptura describe pvc ruptura-data | grep -F no-such-class || fail "describe pvc does not name the class"
  pod_error '{"level":{"scope":"container"}}' 'level.scope: "container" is not available in this version' \
    'Failed: level.scope: "container" is not available in this version'
  kubectl -n ruptura create quota none --hard=pods=0
  pod_error '{}' "volume claim ruptura-data is Pending" "volume claim ruptura-data is Pending"
  expect troubleshoot/pod-error.md "What Kubernetes says" "exceeded quota"
  pod_error '{"storage":{"type":"ephemeral"}}' "engine pod not created" "engine pod not created: .*exceeded quota"
  kubectl -n ruptura delete quota none
  pod_error '{}' "Running" "Running: "
  set_spec '{"apiKeyRef":"no-such-secret","input":{"prometheus":{"url":"https://mock.mocks.svc","tls":{"ca":{"configMapKeyRef":{"name":"gone","key":"ca.crt"}}}}}}'
  expect troubleshoot/pod-error.md "Command to run" "change not applied, the running engine is kept" 120
  set_spec '{"apiKeyRef":null,"input":null}'
  wait_running
  step troubleshoot/pod-error.md "Read the logs"
  step troubleshoot/pod-error.md "No phase at all"
}

cd "$work"
step get-started.md "3. Install Ruptura"
create_mock
test_prometheus
test_no_forecast
test_no_report
test_no_alert
test_plugin
test_pod_error
note "all passed"
