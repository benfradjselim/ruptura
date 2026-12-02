# Replay bench

Replays recorded experiments through detectors, one step at a time and past
only, and scores them with one judge. The method follows Campos, Costa, Vieira,
"Online Failure Prediction for Complex Systems: Methodology and Case Studies",
IEEE TDSC 20(4), 2023, doi:10.1109/TDSC.2022.3192671.

- `ruptura_bench/experiment.py`: the experiment format, shared with the
  signature registry (manifest, Parquet series, limits, events, labels).
- `ruptura_bench/replay.py`: the replay loop and the causality check.
- `ruptura_bench/judge.py`: predictions as (lead, window) pairs; recall,
  precision, specificity, negative predictive value, and the three ranking
  measures. Accuracy is never computed.
- `ruptura_bench/converters/`: one converter per data source.
- `tests/test_wiring.py`: the bench's own wiring tests.

This directory holds code only. Recorded data and results are not published
here.

```
pip install -r requirements.txt
python3 -m pytest tests
```
