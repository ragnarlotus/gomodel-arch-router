# GoModel Arch-Router

An independent Decisions API extension for [GoModel](https://github.com/ENTERPILOT/GoModel) and [Arch-Router-1.5B](https://huggingface.co/katanemo/Arch-Router-1.5B), intended for Open WebUI router models.

## Architecture

The extension uses GoModel's public `ext.RegisterRoutes` and `run.Run` APIs. It is statically linked into a custom GoModel executable, not deployed as another service. The upstream source and dashboard are not patched.

```text
Open WebUI
  POST /arch-router/decisions
        |
        v
GoModel + Arch-Router extension
  POST /v1/chat/completions (same gateway, loopback)
        |
        v
llama.cpp / Arch-Router
```

The inner request uses the caller's bearer credential and configured user-path header. GoModel continues to resolve providers, enforce access, and record inference requests. No provider URLs, API keys, or installation-specific addresses are stored here.

The first version supports **mutually exclusive routing conditions**. The official model prompt is fetched from a pinned model-card revision at build time and embedded in the binary. The selected route maps to probability 1; other routes map to 0. These are selection signals, **not calibrated probabilities**. The reserved result `other` sets every score to 0, allowing Open WebUI to use its default route. Independent relevance scoring for tool search or permissions is not provided by this adapter.

## Compatibility

- GoModel **v0.2.15** (commit `6441ef50253ddacc3421f3cf5f64721a2f6bbcf8`)
- Go **1.27.5**
- Arch-Router-1.5B through a GoModel provider that supports structured chat completions
- Open WebUI's predicate-based router Decisions contract

The first target is a plain HTTP listener on a private network. The internal call uses the configured local port, base path and scheme. Native HTTPS requires a certificate valid for the loopback address and trusted by the host; mutual TLS is not implemented. Restart the gateway after changing its listener settings. The default upstream timeout is 12 seconds, below Open WebUI's 15-second decision deadline.

## Build and test

Provide the pinned GoModel source tree with the official prebuilt dashboard unpacked into it. The release includes a checksummed dashboard archive. The build script creates an isolated temporary Go workspace, runs extension tests and vet, and builds the combined executable. It does not modify the upstream source.

```sh
bash scripts/build.sh /path/to/gomodel-source /path/to/output/gomodel-arch-router
```

The optional smoke test starts a temporary gateway with an isolated SQLite database:

```sh
bash scripts/smoke.sh /path/to/output/gomodel-arch-router
```

## API

Configure the Decisions API base URL to the gateway with the suffix `/arch-router` (Open WebUI appends `/decisions`). Select the actual provider-qualified Arch-Router model ID and a gateway key authorized for the extension and the selected chat model. A master key is suitable for the initial local test; prefer a restricted managed key for deployment.

Request:

```json
{
  "model": "router-provider/arch-router",
  "input": "Generate a chart from the supplied data.",
  "questions": [
    {"type": "predicate", "name": "route_0", "instructions": "Software development"},
    {"type": "predicate", "name": "route_1", "instructions": "Chart generation"}
  ]
}
```

Response:

```json
{
  "answers": [
    {"type": "predicate", "name": "route_0", "probability": 0},
    {"type": "predicate", "name": "route_1", "probability": 1}
  ]
}
```

The request input is the rendered Open WebUI text, including any conversation history it supplies. Each question must have a unique non-empty name and instructions. The maximum HTTP request body is 1 MiB; the model's configured context window remains the effective inference limit. Malformed input, upstream timeouts, invalid model output and unknown routes return errors rather than guessing.

## License

This extension is released under Apache-2.0. GoModel and the Arch-Router model card and weights retain their upstream licenses and attribution. They are not vendored in this repository.
