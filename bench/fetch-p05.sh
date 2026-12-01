#!/bin/bash
# Fetches the series of the Phase 0.5 P test from the lab's Prometheus into the
# run directory, for the p05 converter. Run on the lab node after the run.
# Usage: fetch-p05.sh RUN_DIR START END   (RFC 3339 times of the run)
set -eu
R=$1; S=$2; E=$3
K=/etc/kubernetes/static-pod-resources/kube-apiserver-certs/secrets/node-kubeconfigs/localhost.kubeconfig
P="oc --kubeconfig=$K -n openshift-monitoring exec prometheus-k8s-0 -c prometheus -- promtool query range --start=$S --end=$E --step=30s http://localhost:9090"
$P 'container_memory_working_set_bytes{namespace="fab-p",container="app"}' > $R/usage.txt
$P 'kube_pod_container_resource_limits{namespace="fab-p",resource="memory",container="app"}' > $R/limits.txt
wc -l $R/usage.txt $R/limits.txt
