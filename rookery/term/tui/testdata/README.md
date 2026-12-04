# Labelled recordings

`casts/` holds recordings of Claude Code 2.1.325 and Codex 0.167.1, recorded on 2026-11-14 in throwaway folders with
made-up names.

Each `NAME.truth.yaml` says which state a person sees on `NAME.cast` over time, as spans `[start seconds, state]`, and
the state at each marker. `none` is no state, and `*` is a redraw blip that is not scored. `holdout/` holds recordings
labelled after the profiles were written, as a check that the profiles were not fitted to the recordings they are
scored on. `measure_test.go` replays each recording through the tree, settling as rookeryd does, and scores the
profile's states against the labels.
