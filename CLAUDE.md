# Project conventions

## Features and hotfixes

- `notes/note.NNNNN.txt` — rough notes (`task scratchfile`).
- `features/feature.NNNNN.md` — feature specs generated from notes (`task feature-claude NOTE_ID=N`, edit with `task feature-edit`).
- `task implement-claude NOTE_ID=N` implements a spec and records it in `docs/IMPLEMENTED_FEATURES.md`.
- Small fixes/enhancements that are not worth a numbered feature go in `docs/HOTFIX.md`:
  add one row per change (next `H###` ID, date, area, change, files touched), newest last.
