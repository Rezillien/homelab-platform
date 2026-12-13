# Infinimap (dev name)

An endless shared map that players fill one cell at a time, with the GPU
model (llama-server) deciding what is there. Design:
`docs/infinimap.md`; This directory is
the server; the page is embedded from
`internal/web/static`.

## Layout

| Package | What |
|---|---|
| `internal/world` | the world in memory and its snapshot file: paths (`""`, `"12,-3"`, `"12,-3/4,7"`), cells, inner-map themes, the cell cap, the prompt context (ancestors, neighbours) |
| `internal/gen` | the prompt (`prompts.go`: the editable part, the default, the live reload), the JSON Schema, the 16-colour palette, the llama-server call, re-checking the options, the weighted draw |
| `internal/moderate` | the word filter for typed themes, hints and nicknames: the built-in list and `blocked.txt` |
| `internal/settings` | the live settings: user input and region themes on/off, the GPU budget, the per-IP limits, the choice time |
| `internal/play` | the click queue (30 in total, the same cell joins), choosing (`choose.go`), pre-generation (`prefetch.go`), the GPU budget and per-IP windows (`limits.go`), the worker, the SSE hub |
| `internal/server` | the HTTP API (see the package comment) and the page |

## What the prompt learned from the real model

Tested against Qwen3.5-9B on the GPU, 2026-11-30:

- Without a **scale line** for each depth, the world map filled with
  taverns and cellars. The prompt now says what one cell is at each level
  (an area, a place, a part, a thing, a detail).
- Without **colour meanings**, a tavern came out `meadow` and an alley
  `deep`. The system prompt now lists what each palette name stands for.
- The name pattern lists the allowed characters. llama.cpp's grammar
  converter silently ignores `\S`, which let five-word names through, and
  the model got around `[^ ]` with CJK letters and commas. The server checks
  every option again (`gen.Parse`), so a gap in the grammar never reaches
  the map.
- Two-word names in pretty-printed JSON were ~220 tokens a cell, 40% of
  it whitespace. One-word names and "write the JSON compactly" bring it to
  ~95 tokens (2.3 s instead of 3.5 s on the 9B).
- One word, enforced: the pattern also forbids hyphens and inner capitals,
  or the model writes "Gilded-Grove" or "GildedGrove".
- Pre-generation (`internal/play/prefetch.go`) only pays off if it starts
  next to the newest cell and accepts answers missing one new neighbour:
  with neither, 1 of 12 player-like clicks was instant; with both, 7 of 12.

## Run it locally

Needs a llama-server, e.g. `kubectl -n ai port-forward svc/llama-server 18080:8080`.

```sh
cd apps/infinimap
go test ./...
LISTEN=127.0.0.1:8080 LLM_URL=http://127.0.0.1:18080 WORLD_THEME=Medieval go run ./cmd/infinimap
```

| Variable | Default |
|---|---|
| `LISTEN` | `:8080` |
| `LLM_URL` | `http://llama-server:8080` |
| `WORLD_THEME` | `Medieval` |
| `MAX_CELLS` | `200000` |
| `QUEUE_MAX` | `30` |
| `MAX_WATCHERS` | `500` |
| `PREFETCH` | on (`off` disables) |
| `PROMPT_DIR` | unset: the built-in prompt and settings. A directory with `system.txt`, `scale.txt` and `settings.json`, re-read every 10 s (the chart mounts its `prompt` and live `game` values there) |
