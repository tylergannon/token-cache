# Token Cache

A standalone macOS workspace for topical research caches. The SwiftUI window and menu bar item use the SKGo Apple shell. A Go store runs inside the bundle and serves the generated SKGo native query and command over loopback.

## Open the local build

```sh
open "$HOME/src/token-cache/dist/Token Cache.app"
```

Start with **New Cache**. Use **Cache Actions** beside **Add Source** to add a subtopic, edit refresh metadata, clone the selected cache, or reveal its folder. Add text, a web URL, or a video URL and timestamp with an optional local screenshot. **Build Index** writes a Markdown index with citations. **Inspect Citation** in the Index tab takes you to the stored source. The menu bar tray icon reopens the window.

## Local data

The default library lives in `~/Library/Application Support/Token Cache/Topics`. Set `TOKEN_CACHE_ROOT` in the environment when launching the executable directly to use a different library. Each cache folder contains `topic.json`, `sources.json`, `library/`, and `index/README.md` after a build. Source paths in the catalog and index are relative. **Clone Cache** copies one cache into the local library. **Import Cache** copies an existing v1 folder into the library with a fresh identity. Child topics are independent folders.

The index groups sources by type and points to the evidence. Refresh cadence and rate limits are stored as metadata. In the macOS app, text and screenshots come from local files, and added URLs remain references. This proof has no scheduled refresh, public web retrieval, video playback, sync, or publishing. The app does not require Mission Control. This repository contains source only. Local research data and proof artifacts are kept separately.

## Rebuild

Use the official Apple Silicon SKGo CLI v0.47.0, Go 1.27.5, VitePlus 1.10.0 on PATH, full Xcode, and mise. The native SDK selects Zig 0.17.0 and XcodeGen 2.46.0. Run:

```sh
./scripts/build-macos.sh
open native/build/macos/DerivedData/Build/Products/Debug/TokenCache.app
```

The SKGo plugin lock records native-shell v0.1.5 and its artifact checksum. The application is currently a local debug-build prototype.

## AXI proof

The delivered CLI and separate native bundle default to the same isolated library at `~/Library/Application Support/Token Cache AXI Proof/Topics`. The two builds have separate default libraries.

```sh
"$HOME/src/token-cache/dist/token-cache"
open "$HOME/src/token-cache/dist/Token Cache AXI.app"
```

Run the CLI with no arguments to see the topic hierarchy, recent evidence, and a copyable next action. Root `--help` shows the same dashboard with a pointer to `--manual`, the full reference. Use either `--manual` or `--help` after a group or subcommand for its options and examples. Topics accept exact IDs, names or hierarchy paths such as `'Research/Session recovery'`. Common detail views use readable text. Scripts that parsed the previous implicit TOON output should pass `--format toon`. Use `--format json` for JSON. An explicit `--fields` projection still emits TOON unless a format is given.

With the rebuilt app and CLI pointed at the same library, use **Reload Library** in the native sidebar or status menu after a CLI change. For an explicit library, pass `--root` to the CLI or set `TOKEN_CACHE_ROOT` for both. A portable export contains one topic with its catalog, evidence and index. Import gives it a new local identity. The shared lock is used by the CLI and rebuilt app. Keep the original app on its own library during the proof.

```sh
go build -tags token_cache_axi_proof -o dist/token-cache ./cmd/token-cache
./scripts/build-macos.sh axi-proof
```

Explicit JSON and TOON retain the previous structured root `--help` reference.

### CLI web sources

On Linux x86-64, `source add --kind web` uses LightPanda to render a controlled HTTP fixture on a numeric IPv4 loopback address. It saves the original URL, including the query, and the visible text of a single substantive `<main>` or `role="main"` element. This supports static HTML and pages whose scripts populate that element. PDF input is rejected.

Set `TOKEN_CACHE_LIGHTPANDA` to the official Linux x86-64 executable or put it on `PATH` as `lightpanda`. The CLI verifies the executable against the pinned LightPanda 1.0.12 SHA-256 `a7b96c2317f02e88c268587a1907834b88dcb89705d402bdd8928620202cb060`. The release tag resolves to `b816f7e4bec9c002469bf69f28736fd6af5a640c`. The runtime requires `bwrap`, `socat`, Bash, and permission to create unprivileged namespaces. [Official release artifact](https://github.com/lightpanda-io/browser/releases/download/1.0.12/lightpanda-x86_64-linux)

```sh
token-cache source add 'Rex' --kind web --title 'Documentation' --url 'http://127.0.0.1:8080/docs?version=current'
token-cache source view 'Rex' 'Documentation' --full
```

Serve a successful UTF-8 `robots.txt` response and a UTF-8 `text/html` document on the same fixture origin. The CLI checks robots rules, limits each run to eight upstream requests and eight seconds, and rejects redirects, off-origin requests, unsupported site policies such as CSP, and HTTP failures including 429. It stores evidence only after rendering and validation succeed.

### Local invocation log

Token Cache 0.4.1 uses Axolotl v0.1.0 to record each CLI attempt and the exit status on normal return. The shared ledger is `$XDG_STATE_HOME/axolotl/invocations.log` when the state root is absolute, or `~/.local/state/axolotl/invocations.log` otherwise. Each record has a fixed space-separated metadata prefix. An attempt includes the original individually quoted arguments. Match it to the result by invocation ID.

Axolotl uses the caller's `AXOLOTL_CALLER` override or infers from a single recognized caller marker. `AXOLOTL_SESSION` accepts an opaque, non-sensitive label. Logging is best effort. Set `AXOLOTL_LOG=0` for an individual invocation or process to disable it before state access.

The log records all arguments, including rejected input, without redaction. Keep secrets out of arguments, including URL credentials, query parameters and inline notes. For local text, `--file` records the path rather than the file contents. Use logging opt-out for private invocation metadata. [Axolotl log format and configuration](https://github.com/tylergannon/axolotl/blob/v0.1.0/README.md#invocation-log)
