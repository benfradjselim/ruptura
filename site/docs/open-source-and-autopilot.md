# Open source and Autopilot

Ruptura is open source under the Apache License 2.0. Ruptura Autopilot is the paid edition, built on the same engine, for teams that run many clusters or need more depth. Everything you can do with the open source engine stays open source.

## In the open source engine

- Signals every cluster already has: Prometheus, the Kubernetes API, OpenTelemetry (OTLP) and Kubernetes Events
- Detection of every failure in the [catalog](https://github.com/benfradjselim/ruptura/tree/main/failures)
- Prediction of the failures marked `predictable`, from trends toward a known limit
- Simple log patterns inside catalog cards (planned for February 2027)
- One cluster
- A read-only MCP server
- The web console and the OpenShift console plugin

## In Ruptura Autopilot

Some of these are still in development; the [roadmap](community/roadmap.md) says what comes when.

- eBPF signals from the kernel
- Deeper log analysis: templates and correlations across sources
- Failures that combine several causes, and failures spreading from pod to node to cluster
- Several clusters, including Red Hat Advanced Cluster Management and hosted control planes
- A learning loop: a failure Ruptura did not know becomes a new card, checked by your team before it is switched on
- Actions you approve: restart, scale, roll back
- A catalog reviewed and tested by the Ruptura team
- Support with a service level agreement
- A package for disconnected (air-gapped) installs
- Reports for DORA operational resilience requirements

## How we decide

A feature goes to the open source engine when every cluster can use it with the signals it already has. It goes to Autopilot when it needs extra collection (eBPF), spans clusters, acts on the cluster, or needs our team to review and support it.

To talk about Autopilot, write to contact@getruptura.dev.
