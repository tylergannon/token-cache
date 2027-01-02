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

### CLI local originals

Use `source add --kind local --file PATH` to copy an explicitly selected PNG, JPEG, GIF, WebP, MP4, UTF-8 TXT, HTML or PDF original up to 8 MB into a topic. The catalog records its original filename and the stored path. HTML is retained as plain text with a `.html.txt` suffix and its original bytes. The import reads from the filesystem.

```sh
token-cache source add 'Rex' --kind local --title 'Original field report' --file ./report.pdf
token-cache index build 'Rex'
token-cache index follow 'Rex' 'Original field report'
```

Use `source list 'Rex' --kind local` to browse original files. A registered Subject library can find them by title or original filename in the index. Use `--kind text` for text notes or a local UTF-8 file with a readable CLI excerpt.

### CLI local video derivatives

Use `source derive` on a retained local MP4 with audio up to two minutes long. The command uses FFmpeg from PATH and a local Python interpreter with faster-whisper. Pass an existing local CTranslate2 model folder with `--model` and choose its Python environment with `--python` if needed. The command runs offline.

```sh
token-cache source derive 'Rex' 'Recorded demo' --model ./whisper-model --python ./speech-env/bin/python
token-cache index build 'Rex'
token-cache index follow 'Rex' 'Recorded demo' --full
```

The original source keeps its ID and bytes. Its citation links a WebVTT transcript and up to eight PNG stills sampled within speech cues. Use `subject NAME search --in all WORDS` for transcript text in a registered library. Repeating a successful derive reads the existing artifacts. If a stored artifact is unavailable, restore it from a verified copy before retrying.

### CLI web sources

On Linux x86-64, `source add --kind web` uses LightPanda to render an eligible public HTTPS page. It saves the original URL, including the query, and the substantive visible text once the page settles. It prefers one usable `<main>` or `role="main"` landmark and falls back to visible body content. Pages with only navigation or loading text are refused.

Set `TOKEN_CACHE_LIGHTPANDA` to the official Linux x86-64 executable or put it on `PATH` as `lightpanda`. The CLI verifies the executable against the pinned LightPanda 1.0.12 SHA-256 `a7b96c2317f02e88c268587a1907834b88dcb89705d402bdd8928620202cb060`. The release tag resolves to `b816f7e4bec9c002469bf69f28736fd6af5a640c`. [Official release artifact](https://github.com/lightpanda-io/browser/releases/download/1.0.12/lightpanda-x86_64-linux)

```sh
token-cache source add 'Rex' --kind web --title 'Documentation' --url 'https://example.org/docs?version=current'
token-cache source view 'Rex' 'Documentation' --full
```

The origin must serve a successful UTF-8 `robots.txt` and UTF-8 `text/html` document. The CLI limits acquisition to eight upstream requests, including the robots check, and eight seconds. It blocks private networks, WebSockets, redirects, off-origin requests, and unsupported site policies such as CSP. HTTP failures including a subresource 429 stop acquisition. Evidence is stored after rendering and validation succeed.

### Local invocation log

Token Cache 0.4.1 uses Axolotl v0.1.0 to record each CLI attempt and the exit status on normal return. The shared ledger is `$XDG_STATE_HOME/axolotl/invocations.log` when the state root is absolute, or `~/.local/state/axolotl/invocations.log` otherwise. Each record has a fixed space-separated metadata prefix. An attempt includes the original individually quoted arguments. Match it to the result by invocation ID.

Axolotl uses the caller's `AXOLOTL_CALLER` override or infers from a single recognized caller marker. `AXOLOTL_SESSION` accepts an opaque, non-sensitive label. Logging is best effort. Set `AXOLOTL_LOG=0` for an individual invocation or process to disable it before state access.

The log records all arguments, including rejected input, without redaction. Keep secrets out of arguments, including URL credentials, query parameters and inline notes. For local text, `--file` records the path rather than the file contents. Use logging opt-out for private invocation metadata. [Axolotl log format and configuration](https://github.com/tylergannon/axolotl/blob/v0.1.0/README.md#invocation-log)
