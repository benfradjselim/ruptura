# Changelog

## Unreleased

### Experimental

- `oom_loop` failure mode, off by default (`RUPTURA_OOM_LOOP=true` to turn it on). For a workload OOM killed at least 3 times in 24 h with similar memory curves, it reports an undersized limit with the limit to set (plateau × 1.25, rounded up to 16 MiB) or a leak with no limit; otherwise nothing. Scope: at least 6 samples per incarnation (kills after at least 7 min on a 62 s scrape), leaks up to about 17 MiB/min on a 128 MiB limit, no answer out of scope. Tested on synthetic curves on one single-node lab cluster. See [Failure modes](site/docs/failures.md).

### Fixed

- Memory readings used for whole-incarnation curves are dated by their scrape (oldest series in the sum), no longer by the query time: a dead container's last scrape and the zero reading of a new container no longer enter the next incarnation.
