# llm-demo: structured output on the home GPU

A small page that sends JSON Schema tasks to `llama-server` and
shows the reply streaming in, whether it matches the schema, and how fast
it came. LAN-only at
`https://llm-demo.home.example.com`.

## What it shows

| Preset | What constrained decoding is doing |
|---|---|
| Quest generator | creative text in a fixed shape: enums, an integer range, a 3–5 item list |
| Character card | integer stats 1–10 (drawn as bars), a role from a fixed list |
| Event extraction | messy chat message to records: ISO dates by regex `pattern`, `null` when missing |
| Review triage | classification: sentiment and topics from fixed lists, a score, a reply each |
| Fridge recipe | nested lists with quantities and a time budget |
| Your own schema | any schema in the supported subset |

The **constrained decoding** toggle sends the same prompt (with the schema
in it) with or without the grammar. Without it, the model (Qwen3.5-9B when this was measured) breaks the
schema now and then: code fences around the JSON, a field too long.

## How it works

```
browser ── POST /api/generate ──► llm-demo (Go) ── /v1/chat/completions, stream ──► llama-server
        ◄── SSE: token… done ────                  response_format: json_schema
```

- `internal/presets`: the tasks: system prompt, sample input, schema.
- `internal/llm`: streams from llama-server's OpenAI-compatible API. The
  schema goes through byte for byte, because the grammar keeps the
  properties in schema order. Thinking is off
  (`chat_template_kwargs.enable_thinking: false`).
- `internal/schema`: validates the reply against the schema, so the page
  can show the result with the constraint off too. Supports `type`,
  `properties`, `required`, `additionalProperties`, `items`, `enum`,
  `const`, `minLength`/`maxLength`, `pattern`, `minimum`/`maximum`,
  `minItems`/`maxItems`. A custom schema with any other keyword is
  refused, so nothing passes by being skipped.
- `internal/server`: the API, one generation at a time (a 20 s queue, then
  "busy"), 4,000-character input, 16 KB schema, 1,200 tokens, 3 min per
  request.
- `internal/web/static`: the page. No build step, nothing from other
  origins, a strict CSP. Model output only reaches the DOM as
  `textContent`.

## Run it locally

Needs a llama-server somewhere, e.g. a port-forward from a box with
cluster access: `kubectl -n ai port-forward svc/llama-server 18080:8080`.

```sh
cd apps/llm-demo
go test ./...
LISTEN=127.0.0.1:8080 LLM_URL=http://127.0.0.1:18080 go run ./cmd/llm-demo
```

| Variable | Default |
|---|---|
| `LISTEN` | `:8080` |
| `LLM_URL` | `http://llama-server:8080` |
| `PARALLEL` | `1` (match llama-server's `--parallel`) |
| `MAX_TOKENS` | `1200` |
