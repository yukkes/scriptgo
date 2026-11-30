# scriptgo タスク一覧

[PLAN.md](PLAN.md) に基づき、Pi Coding Agent 本体の自動変換と PiG と同じ Go ライブラリ群による移植を実現するための作業一覧。

## 運用ルール

- **状態の表記**: `[x]` 完了、`[-]` 作業中、`[ ]` 未着手。
- **対象リポジトリの表記**: 特に記載のない項目は本リポジトリ（`scriptgo`）の作業。`[pi-scriptgo]` 付きは Pi 移植側リポジトリの作業。
- **進め方**: 1 タスクごとに `examples/` の比較テストまたは単体テストを追加し、`scripts/test-examples.sh` と `scriptgo scan` で退行がないことを確かめてから次へ進む。Pi 本体の TS コードには一切パッチを当てない。

---

## 完了済み（基盤・初期構文）

- [x] `typescript-go`（v7.0.2）をサブモジュール＋shim 方式で同一プロセスに組み込み、`build` / `scan` CLI を作成
- [x] 基本型（`number`, `string`, `boolean`, `void`）、算術・比較・論理演算、IEEE 754 リテラル定数畳み込み（`examples/basics.ts`）
- [x] 関数宣言・アロー関数・クロージャ、省略引数・既定値引数・可変長引数 `...rest`（`examples/params.ts`）
- [x] クラス（フィールド、コンストラクタ、パラメータプロパティ、メソッド、getter/setter、static）（`examples/classes.ts`）
- [x] プログラム内クラス間の単一継承（`<Class>Like` インターフェース、構造体埋め込み、`self` による仮想ディスパッチ、`super`、`instanceof`）（`examples/inheritance.ts`）
- [x] 単一 Go パッケージへの複数 TS モジュール出力、名前衝突回避、ES モジュール順の `init_<stem>()` 実行、default / namespace import と re-export の一部（`examples/modules/`）
- [x] オプショナルチェーン `?.`（プロパティ・要素・呼び出しの短絡評価）と Null 合体演算子 `??`（`examples/chains.ts`）
- [x] オブジェクト・配列の分割代入（変数宣言・関数引数・入れ子・リネーム・既定値）（`examples/destructuring.ts`）
- [x] `Array<T>`、挿入順を保つ `Map<K, V>` / `Set<T>`、配列スプレッド（`examples/sets.ts`）
- [x] `github.com/dlclark/regexp2` による正規表現（リテラル、`new RegExp`、`test` / `exec` / `split` 等）（`examples/regex.ts`）
- [x] `Error` と基本的な `throw` / `try` / `catch` / `finally`（`examples/errors.ts`）

---

## フェーズ 1: 基本構文と標準組み込みの仕上げ（`tui` の構文ブロッカー解消）

`tui` パッケージ（47 ファイル）の `scriptgo scan` で検出された未対応構文（外部 `import` を除く）をすべて解消する。

### 1.1 作業中の型と演算の完了
- [x] **タプル型と辞書型 `Record<string, V>` の仕上げ**（`gen/emit/types.go`, `gen/emit/expr.go`, `rt/record.go`, `examples/records.ts`）
  - 完了条件: `codes["missing"] ?? "none"` のように `Record` 要素アクセスと異なる型を結ぶ `??` / `||` が正しく型付けされ、`examples/records.ts` が Node と完全一致する。

### 1.2 制御構文・モジュール構文・呼び出しの一般化
- [x] **`try` / `catch` / `finally` 内の `return` / `break` / `continue` 対応**（`gen/emit/stmt.go`, `rt/errors.go`）
  - 名前付き戻り値と脱出種別タグを用い、補助関数を増やさずに `finally` 実行後の関数リターン・ループ脱出を再現する。
  - 完了条件: `examples/errors.ts`（または新規例）に `try` 内 `return` / `break` / `continue` + `finally` のケースを追加して Node と一致する。
- [x] **残りの `export` 構文の対応**（`gen/emit/program.go`, `gen/emit/emit.go`, `gen/emit/classes.go`, `gen/emit/calls.go`）
  - `export { a, b as c }`、`export * from "./mod"`、`export * as ns from "./mod"`、`export type`、無名 `export default function` / `class`、`new ns.Class()`、関数オーバーロードシグネチャを漏れなく処理する。
  - 完了条件: `examples/modules/` で全再公開・名前空間パターンが Node と一致し、`tui` 走査の `export statement` 未対応が 0 件になる。
- [x] **関数呼び出し・生成式の一般化**（`gen/emit/calls.go`, `gen/emit/expr.go`, `examples/calls.ts`）
  - 関数リテラル以外のコールバック変数渡し（`arr.map(fn)`、`filter(Boolean)`、`map(String)`、`replace(re, fn)`）、スプレッド引数（`fn(...args)`、`push(...arr)`、`Math.max(...nums)`、`console.log(...vals)`）、括弧付き式・関数値式の呼び出し、タグ付きテンプレートリテラルに対応。
  - 完了条件: `examples/calls.ts` が Node と一致する。
- [x] **`in` 演算子と `delete` 演算子の対象拡大**（`gen/emit/expr.go`, `gen/emit/stmt.go`, `rt/dynamic.go`, `rt/console.go`）
  - `*rt.Record[V]` に加え、`rt.Value` に対する `"key" in obj` および `delete obj[k]` / `delete obj.k`（文・式とも）に対応。

### 1.3 標準組み込みオブジェクト・メソッドの拡充
- [x] **文字列・正規表現メソッドの残り対応**（`gen/emit/calls.go`, `rt/strings.go`, `rt/regexp.go`, `examples/builtins.ts`）
  - `matchAll`、文字列パターン＋コールバック関数の `replace` / `replaceAll`、件数制限付き `split`、`trimStart` / `trimEnd`、`indexOf` / `lastIndexOf` / `includes` / `startsWith` / `endsWith` の位置指定、`codePointAt`、`isWellFormed`、`String.fromCharCode` / `fromCodePoint`（あわせて対象ライブラリを ES2024 に更新）。
- [x] **配列・Map・Set の残りメソッド対応**（`gen/emit/calls.go`, `gen/emit/stmt.go`, `rt/collections.go`, `examples/builtins.ts`）
  - `Array.from`、`Array.isArray`、`sort`（安定ソート・既定の文字列比較）、`splice`、`unshift`、`shift`、`reverse`、`concat`、`fill`、`find` / `findIndex` / `findLastIndex`、`flatMap`、初期エントリ付き `new Map([...])`、プリミティブ値の `Map.get`（`GetValue`）、`Map.keys()` / `values()`、`Set.values()`、分割代入付き `for-of` に対応。
- [x] **グローバル・`Number`・`Math`・`Object`・`Symbol` 組み込み**（`gen/emit/calls.go`, `rt/number.go`, `rt/dynamic.go`, `examples/builtins.ts`）
  - `Number.isFinite` / `isNaN` / `isSafeInteger` / `parseInt` / `parseFloat`、`toFixed`、`toString(radix)`、グローバル `isFinite` / `parseFloat`、`Math.random` / `sign`、`Object.keys` / `values` / `entries` / `assign` / `freeze`、`Symbol` / `Symbol.for`、`structuredClone` に対応。
- [x] **`Intl.Segmenter` 組み込み**（`rt/segmenter.go`, `gen/emit/`, `examples/builtins.ts`）
  - グラフェム（ZWJ 絵文字・国旗・結合文字含む）・単語・文分割と `.containing()` を実装し、`examples/builtins.ts` が Node と一致する。
- [x] **`tui` パッケージの構文ブロッカー 0 件の確認**
  - 完了条件達成: `scriptgo scan` を Pi 1.7.0 の `tui` 全 47 ファイル（858 トップレベル文）に実行し、未束縛の外部 npm 依存（`get-east-asian-width`, `marked`, `marked-cjk-friendly` の 4 件）以外の `blockedUnits` が **0** であることを確認。

---

## フェーズ 2: オブジェクト型とユニオン型の静的化（`rt.Value` 退化の削減）

Pi 本体で多用されるオブジェクト型・spread・判別共用体を Go の静的な型へ写し、コード膨張と動的呼び出しを抑える（[PLAN.md §2.3](PLAN.md)）。

- [x] **名前付き `interface` とオブジェクト型 `type` の `struct` 生成**（`gen/emit/structs.go`, `gen/emit/types.go`, `gen/emit/program.go`, `gen/emit/expr.go`, `examples/structs.ts`）
  - 固定フィールドを持つ `interface` / `type`（再帰型含む）から Go の `struct` を生成し、オブジェクトリテラル初期化・プロパティ読み書き・省略可能フィールドを静的なフィールド操作にした。
- [x] **無名オブジェクト型と構造的型付けの変換**（`gen/emit/structs.go`, `gen/emit/expr.go`, `examples/structs.ts`）
  - 引数・戻り値のインライン型 `{ x: number; y: number }` の正規化構造体生成と、構造的に互換な別名 `struct` 間の詰め替えヘルパー `conv_A_to_B`・`as_S` を実装。
- [x] **オブジェクト spread と残余プロパティ（`{ ...a, x: 1 }` / `const { x, ...rest } = a`）**（`gen/emit/expr.go`, `gen/emit/destructure.go`, `rt/opt.go`, `examples/structs.ts`）
  - 既知の `struct` 同士は浅いコピー＋フィールド上書きに展開し、Record・動的オブジェクト・配列残余も対応。
- [x] **プリミティブの nullish ユニオン（`number | undefined`, `string | undefined`, `boolean | undefined`）の静的表現**（`rt/opt.go`, `gen/emit/types.go`, `gen/emit/expr.go`）
  - ヒープ割り当てのない値型 `rt.Opt[T]` を採用し、`=== undefined`・`??`・オプショナルチェーン・省略可能フィールドを静的に処理。
- [x] **判別可能なユニオン型（Discriminated Unions）と型の絞り込み**（`gen/emit/structs.go`, `gen/emit/types.go`, `gen/emit/expr.go`, `gen/emit/calls.go`, `examples/unions.ts`）
  - `{ type: "a", ... } | { type: "b", ... }` を Go の封じ込めインターフェース＋分岐ごとの `struct` に写し、`switch (x.type)` と `if (x.type === "a")` の型絞り込みを Go の型アサーションに変換、`examples/unions.ts` が Node と一致。
- [x] **`rt.Value` 境界検査と動的クラスのプロパティ表生成**（`gen/emit/structs.go`, `gen/emit/classes.go`, `gen/emit/expr.go`）
  - `rt.Value` に格納されうるクラスだけを静的に特定して `GetField` / `SetField` を出力（`reflect.MethodByName` 不使用）、`as_<Struct>` / `as_<Union>` の境界変換を整備。
- [x] **`scan` に静的型率メトリクスを追加**（`gen/cmd/scriptgo/main.go`, `gen/emit/emit.go`, `gen/emit/expr.go`）
  - 式のうち静的な Go の型になった数（`typedExprs`）・`rt.Value` 数（`dynamicExprs`）・割合（`typedPercent`）を JSON レポートに出力。

---

## フェーズ 3: パッケージ束縛機構と `tui` マイルストーン実証（マイルストーン 1）

PiG と同じ Go ライブラリを薄いアダプタ経由でつなぐ仕組み（[PLAN.md §2.8](PLAN.md)）を作り、`tui` パッケージでバイナリサイズと動作を実証する。

- [x] **`scriptgo.json` の設計と読み込み実装**（`gen/emit/bindings.go`, `gen/cmd/scriptgo/main.go`）
  - npm パッケージ名 → Go パッケージパスの対応表（短縮文字列・詳細オブジェクト形式）、型オーバーライド、`dynamic` 指定を読み込み、エントリ横の自動検出と `-c` 指定に対応。
- [x] **束縛パッケージのコード生成**（`gen/emit/bindings.go`, `gen/emit/calls.go`, `gen/emit/expr.go`, `gen/emit/types.go`, `examples/bindings/`）
  - named / default / namespace import を Go のエイリアス付き import とパッケージ修飾呼び出し・`New<Class>`・メソッド呼び出しへ変換し、静的な Go 型をそのまま伝播（`examples/bindings/` が Node 24 と一致）。
- [x] **`scriptgo bindgen` と `--check` モードの実装**（`gen/emit/bindings.go`, `gen/cmd/scriptgo/main.go`）
  - 本体が実際に使用する関数・クラス・定数と Go シグネチャ断面を抽出し、`-o` で Go スタブ生成、`--check` で `go/parser` による不足シンボル検査を実装。
- [x] **アダプタ用ランタイムヘルパーの整備**（`rt/adapter.go`）
  - `rt.Must[T]` / `rt.Must0`、`rt.FromSlice` / `rt.ToSlice` を実装。
- [x] **`[pi-scriptgo]` リポジトリの初期セットアップと `tui` 依存アダプタの作成**
  - `pi-scriptgo` に `go.mod` / `scriptgo.json` / `scripts/sync-pig.mjs` を整備し、PiG（`3fa677f2`）から `widthx` / `marked` / `marked-cjk-friendly` 等を LICENSE・SHA-256（`deps/SOURCE`）付きで機械同期、`get-east-asian-width` / `marked` / `marked-cjk-friendly` のアダプタと単体テスト（`adapter_test.go`）を作成。
- [x] **`[pi-scriptgo]` マイルストーン 1 検証: `tui` パッケージのビルドとサイズ計測**
  - 完了条件達成:
    1. Pi 1.7.0 の `tui` 全 47 ファイルを本体パッチ 0 で Go に変換・ビルド（`go build ./gen/tui`・`go vet` 警告 0 件）し、`TestTUIParityWithNode`（`visibleWidth` / CJK 折り返し / `truncateToWidth` / `fuzzyFilter` / キー判定 / `Text` / `Box` / `Input` / `SelectList` / `Markdown`）が Node 24 と完全一致。
    2. 生成物の `.text` サイズは DCE なしの `.a` アーカイブ総計でも 3.34 MiB（`gen/tui` 2.84 MiB + `deps` 0.20 MiB + `rt` 0.29 MiB）vs PiG `tui`+`widthx` 1.85 MiB = **1.81 倍**（リンク後 0.72 MiB vs 2.71 MiB = 0.27 倍）と **2 倍以内** を確認。

---

## フェーズ 4: 非同期処理（`async` / `await` / ジェネレータ）と協調スケジューラ

関数分割を行わずに JS のシングルスレッド意味論と microtask 順序を再現する（[PLAN.md §2.5](PLAN.md)）。

- [x] **シングルトークン協調スケジューラとタイマーの実装**（`rt/loop.go`, `examples/async.ts`）
  - 同時に 1 つの JS ゴルーチンだけが実行権トークンを持つスケジューラ、microtask キュー、`queueMicrotask`、`setTimeout` / `clearTimeout`、`setImmediate` を実装し、`examples/async.ts` の実行順が Node 24 と完全一致。
- [x] **`rt.Promise[T]` と `async` / `await` のコード生成**（`rt/promise.go`, `gen/emit/`, `examples/async.ts`）
  - `new Promise`、`Promise.resolve` / `reject` / `all` / `allSettled` / `race`、`.then`（Promise 平坦化含む） / `.catch` / `.finally`、`async` 関数・メソッド・アロー関数（関数分割なし）と `await`・例外伝播を実装。
- [x] **Go のブロッキング処理と `AbortSignal` のブリッジ**（`rt/loop.go`, `rt/abort.go`, `examples/async.ts`）
  - 裏ゴルーチンで Go ライブラリを並列実行する `rt.Async` / `rt.AsyncVoid` と、`AbortController` / `AbortSignal` ↔ `context.Context` ブリッジを実装。
- [x] **ジェネレータ（`function*`）と非同期ジェネレータ（`async function*` / `for await`）の対応**（`rt/generator.go`, `gen/emit/`, `examples/generators.ts`）
  - 同期 `function*`・非同期 `async function*`、`yield` / `yield*`、`for-of` / `for await`、途中 `break` 時の `finally` 即時実行、例外伝播を実装し、`examples/generators.ts` が Node 24 と完全一致。

---

## フェーズ 5: ワークスペース分割と Node 組み込みランタイム

モノレポ構成の Pi 全体を高速に分割ビルドし、システム操作・通信を動かせるようにする（[PLAN.md §2.1, §2.7](PLAN.md)）。

- [x] **マルチパッケージ（npm ワークスペース）出力対応**（`gen/emit/workspace.go`, `gen/cmd/scriptgo/main.go`, `examples/workspace/`）
  - `scriptgo.json` の `workspace` 設定からパッケージごとに独立した Go パッケージを出力し、公開シンボル・クラス・構造体メンバの大文字化と `Init()` によるパッケージ間初期化順を実装（`examples/workspace/` が Node 24 と一致）。
- [x] **`Uint8Array` / `Buffer` と `JSON` の実装**（`rt/buffer.go`, `rt/json.go`, `gen/emit/`, `examples/buffers.ts`）
  - `[]byte` を裏に持つゼロコピー表現 `*rt.Bytes`、`Buffer.from` / `alloc` / `concat` / `byteLength` / `isBuffer`、UTF-8 / Base64 / Base64URL / Hex エンコード・デコード、`TextEncoder` / `TextDecoder`、`JSON.parse` / `JSON.stringify` を実装（`examples/buffers.ts` が Node 24 と一致）。
- [x] **Node 組み込みモジュール: ファイル・パス・OS・ユーティリティ**（`rt/node/`, `examples/nodeapi/`）
  - `node:path`、`node:os`、`node:url`（`URL` / `fileURLToPath` / `pathToFileURL`）、`node:events`（`EventEmitter`）、`node:util`（`stripVTControlCharacters` / `format` / `inspect`）、`node:fs` および `node:fs/promises` を実装し、`examples/nodeapi/` が Node 24 と完全一致。
- [x] **Node 組み込みモジュール: プロセス・ストリーム・端末**（`rt/node/`, `rt/node/node_test.go`, `examples/nodeapi/`）
  - `node:process`（`argv`, `env`, `cwd`, `chdir`, `exit`, `nextTick`, `stdin`/`stdout`/`stderr`）、`node:child_process`（`execFileSync`, `spawnSync`, `execFileAsync`, `AbortSignal` 連動）、`node:stream`（`PassThrough`, `ReadableFrom`）、`node:readline`、`node:tty`、`node:buffer` を実装し、単体テスト・Node 比較テストを確認。
- [x] **Node 組み込みモジュール: HTTP・`fetch`・暗号・圧縮**（`rt/node/`, `rt/node/node_test.go`, `examples/nodeapi/`）
  - `net/http` ベースの `fetch`（独立サブパッケージ `rt/node/fetch`、ストリーミング `BodyStream()`、`Headers`、`AbortSignal`、PiG 準拠の接続タイムアウト 10 秒）、`node:http` / `https`、`node:crypto`（ハッシュ・HMAC・乱数・UUID・`timingSafeEqual`）、`node:zlib`（`gzip`/`gunzip`/`deflate`/`inflate`）を実装。
  - 完了条件達成: `examples/nodeapi/` を含む全 21 例が Node 24 と一致、`go test ./...` 通過、`basics` / `nodeapi` バイナリに `net/http` がリンクされないこと（0 シンボル）を確認。

---

## フェーズ 6: Pi 全体の結合・E2E 検証・自動追従 CI（マイルストーン 2）

`pi-scriptgo` にて Pi 全体のバイナリを組み立て、PiG 水準のサイズ・性能と無修正での本家追従を達成する（[PLAN.md §2.8, §3, §4](PLAN.md)）。

- [x] **`[pi-scriptgo]` 全 4 パッケージの `scan` と `bindgen` 断面確定**
  - Pi 1.7.0 の `coding-agent` 依存閉包となる全 8 ワークスペースパッケージ（`schema`, `telemetry`, `tui`, `mcp`, `codemode`, `ai`, `agent`, `coding-agent`）全 633 ファイル・9,274 トップレベル文に対して未対応構文 **0 件（100.00% 通過）** を達成し、`scriptgo bindgen` で全外部 npm 依存の使用 API 断面（`pi-scriptgo/deps/BINDGEN_SURFACE.txt`）を確定。
- [x] **`[pi-scriptgo]` 分類 A（Go 定番ライブラリ）のアダプタ作成と単体比較テスト**
  - `proper-lockfile`（`gofrs/flock`）、`@silvia-odwyer/photon-node`（`golang.org/x/image`）、`quickjs-wasi`（`tetratelabs/wazero`）、Bedrock SDK（`aws-sdk-go-v2` SigV4 + `eventstream`）、HTTP プロキシ（`http-proxy-agent` / `https-proxy-agent` / `undici` → `net/http`）のアダプタを実装し、`TestCategoryAAdapters` 全 5 スイート通過を確認。
- [x] **`[pi-scriptgo]` 分類 B（PiG の純 Go 実装パッケージ）の取り込み自動化とアダプタ作成**
  - コミットハッシュ・LICENSE・各ファイルの SHA-256（`SOURCE`）を記録して PiG（`3fa677f2`）から 194 ファイルを機械同期（`scripts/sync-pig.mjs`）し、`yaml`、`minimatch`、`diff`、`semver`、`ignore`、`cross-spawn`、`hosted-git-info`、`lovely-mermaid`、`typebox` / `typebox/compile`、`partial-json`、`chalk`、`highlight.js`（`chroma/v2`）のアダプタを作成、`TestCategoryBParityWithNode` で Node 24 との完全一致を確認。
- [x] **`[pi-scriptgo]` 分類 C（LLM プロバイダ SDK）の自作 HTTP/SSE アダプタ実装**
  - `openai`、`@anthropic-ai/sdk`、`@google/genai` について公式 Go SDK を使わず PiG と同じ `net/http`＋共通 SSE パーサ（`deps/llmsse`）で薄く自作し、`TestCategoryCMockSSEAdapters` でモック SSE サーバー（OpenAI / Anthropic + `APIError` / Gemini）のイベント列・ヘッダ・エラーを検証済み。
- [x] **`[pi-scriptgo]` 分類 D（`jiti` 実行時拡張）のホストブリッジ実装**
  - PiG と同じ Node 子プロセスブリッジ（`deps/jiti/jiti_node.go`）を既定実装し、単一バイナリ完結用の `goja` 組み込みオプション（`//go:build goja`、`deps/jiti/jiti_goja.go`）を併設して両ビルドタグで `TestJitiExtensionLoader` 通過を確認。
- [ ] **`[pi-scriptgo]` マイルストーン 2 検証: Pi 全体の E2E テストと性能・サイズ計測**
  - 完了条件:
    1. Pi 本体のパッチ 0 で単一バイナリ `pi` が生成される。
    2. `--version`、モック LLM による `-p` 会話実行、RPC モード、TUI 起動、比較テストスイートが通る。
    3. マシンコード（`.text`）**40 MB 以下**、`--version` **200 ms 以下**、TUI 待機時 RSS **80 MB 以下**を満たす。
- [ ] **`[pi-scriptgo]` 本家タグへの自動追従 CI と過去版遡及テスト**
  - Linux ランナー上で「本家の新タグ検知 → `scan` & `bindgen --check` → `scriptgo build` & `go build -trimpath` → 比較テスト & サイズ上限検査 → リリース（失敗時は不足構文・API 差分の Issue 自動起票）」を回すワークフローを作成する。
  - 完了条件: Pi 1.5.0〜1.7.0 の複数リリースタグを、本体コード無修正のまま同じパイプラインで連続ビルド・通過できることを確認する。
