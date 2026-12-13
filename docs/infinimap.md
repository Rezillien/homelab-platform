# Infinimap

An endless shared map that visitors and a small language model build
together. Live at [map.kazior.dev](https://map.kazior.dev). Code:
[`apps/infinimap/`](../apps/infinimap/) (Go, standard library only, the
page embedded).

## How it plays

- Click an empty cell and the model proposes **3–5 options**, each a
  one-word name, an emoji and a colour, given the world's theme and the 8
  neighbours. The player who clicked picks one; after 30 s the server picks
  by weight. Everyone sees new cells appear live (server-sent events).
- Any cell opens into a **10×10 map of its own**, up to four levels deep:
  a town has a market, the market has stalls. The first visitor inside sets
  its theme.

## Getting a small model to answer fast and on format

- The reply is constrained by a **JSON Schema** that llama-server turns
  into a grammar, and the server **checks every option again**: grammar
  converters silently drop some regex features, and a model will find the
  gap.
- One-word names and compact JSON cut a reply from ~220 to ~95 tokens, and
  a 4B model with speculative decoding is several times faster than the 9B
  it replaced.
- **Pre-generation:** while no click is waiting, the server fills empty
  cells next to the newest ones on maps someone is watching, so most
  clicks are instant.
- The prompt says what one cell *is* at each depth, and what each of the 16
  palette colours means, or the world fills with taverns coloured `meadow`.

## Running it in public

- One GPU, one request at a time: a visible queue (30 at most), per-address
  limits (pending clicks, clicks a minute, open streams) and a **GPU budget**
  of model calls per hour. Past it, the map "rests" with a countdown, and
  pre-generated cells still open.
- Typed themes, hints and nicknames go through a word filter, and live
  settings turn user input off without a redeploy.
- The world is snapshotted to disk, so a deploy keeps it.
- In the cluster: its own namespace, the only kind allowed public routes,
  and a NetworkPolicy that lets it reach exactly the model server. The edge
  adds its own rate limit.
