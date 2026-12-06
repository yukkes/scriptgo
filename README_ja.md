# scriptgo

[![CI](https://github.com/yukkes/scriptgo/actions/workflows/ci.yml/badge.svg)](https://github.com/yukkes/scriptgo/actions/workflows/ci.yml)
[![Docs EN/JA](https://img.shields.io/badge/docs-EN%20%2F%20JA-2563eb?logo=githubpages&logoColor=white)](https://yukkes.github.io/pi-scriptgo/)
[![Go Version](https://img.shields.io/github/go-mod/go-version/yukkes/scriptgo)](go.mod)

[English](README.md) | **日本語**

**実用規模の TypeScript を、人間が読める単体 Go バイナリへ直接コンパイルする TypeScript → Go コンパイラ**

`scriptgo` は [`typescript-go`](https://github.com/microsoft/typescript-go) の型チェッカをプロセス内に直接組み込み、TypeScript の AST から素直で読みやすい Go コードを生成します。
JS エンジンの埋め込みや独自バイトコード、あるいは `async` 関数のステートマシン分解は行いません。関数・クラス・インターフェース・判別可能ユニオンが Go のコードへ 1 対 1 に対応します。
TypeScript コンパイラ自身（`tsc`）の変換・ビルドにも成功しており、TypeScript 公式 conformance テスト **5,907 / 5,907 件すべてで Node.js と完全一致**しています。

```ts
// 入力の TypeScript
interface User {
  name: string;
  score?: number;
}

async function greetAll(users: User[]): Promise<string[]> {
  const out: string[] = [];
  for (const u of users) {
    await Promise.resolve();
    out.push(`${u.name}: ${u.score ?? 0}`);
  }
  return out;
}
```

```go
// scriptgo build で実際に生成される Go コード
func greetAll(users *rt.Array[*User]) *rt.Promise[*rt.Array[string]] {
	return rt.RunAsync(func() *rt.Array[string] {
		out := rt.NewArray[string]()
		for _, u := range users.Items {
			rt.Await(rt.PromiseResolveVoid())
			out.Push(u.name + ": " + rt.NumberToString(u.score.Or(0.0)))
		}
		return out
	})
}
```

> 📖 **技術解説記事（GitHub Pages · EN / JA）**: [https://yukkes.github.io/pi-scriptgo/](https://yukkes.github.io/pi-scriptgo/) — アーキテクチャ図、協調型非同期スケジューラ、DAG パッケージ分割、Pi 1.8.0 の実測ベンチマーク。

---

## 📌 目次
- [主な特長](#主な特長)
- [設計思想としくみ](#設計思想としくみ)
  - [1. プロセス内型チェックによる AST → Go 直接生成](#1-プロセス内型チェックによる-ast--go-直接生成)
  - [2. goroutine 上で JS のシングルスレッド非同期セマンティクスを再現](#2-goroutine-上で-js-のシングルスレッド非同期セマンティクスを再現)
  - [3. npm パッケージを Go ライブラリへ安全にバインド](#3-npm-パッケージを-go-ライブラリへ安全にバインド)
- [クイックスタート](#クイックスタート)
- [互換性とベンチマーク](#互換性とベンチマーク)
- [CLI コマンド](#cli-コマンド)
- [ディレクトリ構成](#ディレクトリ構成)
- [テスト](#テスト)
- [関連プロジェクト](#関連プロジェクト)

---

## 主な特長

| # | 特長 | 概要 | 詳細 |
|:---:|---|---|---|
| **①** | **そのまま読める 1 対 1 の Go 出力** | 関数・クラス・インターフェース・ユニオンを元の識別子名のまま Go の struct / interface / メソッドへ変換します。 | [しくみ](#1-プロセス内型チェックによる-ast--go-直接生成) |
| **②** | **`tsc` 本体で実証済みの互換性** | TypeScript コンパイラ（`tsc`）自身をビルドでき、公式 conformance テスト **5,907 / 5,907 件**で Node.js と完全一致します。 | [互換性とベンチマーク](#互換性とベンチマーク) |
| **③** | **素直な `async`/`await` とジェネレータ** | 単一トークン協調スケジューラにより、`async` 関数をステートマシンに分解せず JS のマイクロタスク順序を保持します。 | [非同期スケジューラ](#2-goroutine-上で-js-のシングルスレッド非同期セマンティクスを再現) |
| **④** | **IPC なしの高速な型チェック** | `microsoft/typescript-go` (`v7.0.2`) をコンパイラに内蔵しており、ビルド時に Node.js プロセスを必要としません。 | [しくみ](#1-プロセス内型チェックによる-ast--go-直接生成) |
| **⑤** | **分割された Node.js ランタイム** | `fs` / `path` / `http` / `fetch` / `crypto` / `stream` / `worker_threads` 等を `rt/node/*` に分離し、未使用モジュールをバイナリにリンクしません。 | [ディレクトリ構成](#ディレクトリ構成) |
| **⑥** | **npm → Go バインディング検証** | `scriptgo.json` で外部 npm パッケージを Go ライブラリに割り当て、`scriptgo bindgen --check` で利用 API の網羅性を自動検査できます。 | [バインディング](#3-npm-パッケージを-go-ライブラリへ安全にバインド) |

---

## 設計思想としくみ

```mermaid
flowchart LR
    TS["TypeScript ソース<br/>(単一ファイル / ワークスペース)"]
    CFG["scriptgo.json<br/>(npm → Go バインディング定義)"]
    CHK["typescript-go<br/>(プロセス内 AST + 型チェッカ)"]
    EMIT["gen/emit<br/>(1 対 1 Go コード生成)"]
    GO["生成された Go パッケージ<br/>+ rt / rt/node/*"]
    BIN["単体ネイティブバイナリ<br/>(go build)"]

    TS --> CHK
    CFG --> EMIT
    CHK --> EMIT
    EMIT --> GO
    GO --> BIN
```

### 1. プロセス内型チェックによる AST → Go 直接生成
`scriptgo` は `typescript-go` を直接組み込み、型付き AST から 1 モジュール 1 ファイル（ワークスペースは 1 パッケージ 1 Go パッケージ）の Go ソースを生成します。
- インターフェース、オブジェクトリテラル、オプショナルプリミティブ（`rt.Opt[T]`）、判別可能ユニオンは動的マップに落とさず静的な Go の struct / sealed interface として出力します。
- 未宣言プロパティの動的追加、プロパティ挿入順序、`any`、ES5 コンストラクタ関数などの動的な JS 仕様は必要な箇所だけ `rt` ヘルパへフォールバックすることで、性能と互換性を両立しています。

### 2. goroutine 上で JS のシングルスレッド非同期セマンティクスを再現
JavaScript では同時に実行されるターンは 1 つだけで、マイクロタスクが厳密な順序で消化されます。
`scriptgo` は `async` 関数やジェネレータを難読なステートマシンに変換せず、**単一実行トークンを受け渡す協調型スケジューラ**（`rt.RunAsync` / `rt.Await`）上の goroutine として実行します。常に 1 つの goroutine だけがトークンを保持するため、読みやすい直線的な Go コードのまま `Promise`・`AbortSignal`・同期 `Generator`・`AsyncGenerator`（`for await`）の JS セマンティクスを保ちます。

### 3. npm パッケージを Go ライブラリへ安全にバインド
実用アプリが依存する外部 npm パッケージは、`scriptgo.json` で Go の薄いアダプタパッケージへマッピングできます。
`scriptgo bindgen -c scriptgo.json --check` を実行すると、対象 TypeScript コードが実際に呼び出している API サーフェスだけを AST から抽出し、Go アダプタ側の過不足を機械的に検証できます。

---

## クイックスタート

必要な環境は **Go 1.27 以上** です（Node.js との出力一致テストを回す場合は **Node.js 24 以上** も必要）。

### 1. クローンとコンパイラのビルド

```bash
git clone --recursive https://github.com/yukkes/scriptgo.git
cd scriptgo

go build -o .work/bin/scriptgo ./gen/cmd/scriptgo
```

### 2. TypeScript ファイルをコンパイルして実行

```bash
# examples/basics.ts を Go パッケージへ変換
.work/bin/scriptgo build examples/basics.ts -o .work/out/basics

# 生成された Go プログラムを実行
go run ./.work/out/basics
```

### 3. マルチパッケージ・ワークスペースのコンパイル

```bash
.work/bin/scriptgo build -c examples/workspace/scriptgo.json -o .work/out/workspace
go run ./.work/out/workspace/app
```

---

## 互換性とベンチマーク

`scriptgo` は Node.js 24 との出力比較、TypeScript コンパイラ（`tsc`）のセルフビルド、および大規模実用アプリ（[`pi-scriptgo`](https://github.com/yukkes/pi-scriptgo)）で継続的に検証されています。

| 検証項目 | 結果 | 詳細 |
|---|---|---|
| **TypeScript `tsc` conformance** (`scripts/tsc-compare.py --limit 0`) | **5,907 / 5,907 完全一致** | 同一 `tsc` ソースを動かした Node.js と終了コード・診断・出力ファイルが完全一致 |
| **言語機能サンプル** (`scripts/test-examples.sh`) | **36 / 36 完全一致** | Node.js 24 と標準出力がバイト単位で一致（`async`, `generators`, `classes`, `enums`, `namespaces`, `regex`, `using`, `nodeapi`, `workspace` 等） |
| **変換後 `tscgo` フル lib `--noEmit`** (`examples/basics.ts`) | **2.21 秒**（Node: 0.94 秒） | Parse 0.61s · Bind 0.20s · Check 1.37s · `.text` **11.78 MiB** |
| **変換後 `tscgo` `--lib es2020`（1 ケース平均）** | **305 ms**（Node: 363 ms） | CLI 1 回起動あたり Node.js より高速 |

---

## CLI コマンド

| コマンド | 内容 |
|---|---|
| `scriptgo build [-c scriptgo.json] <entry.ts> -o <dir>` | TypeScript エントリポイント（または `scriptgo.json` のワークスペース）を `<dir>` 配下の Go ソースへ変換します。 |
| `scriptgo scan [-v] [-c scriptgo.json] <file.ts>...` | TypeScript コードベースを走査し、未対応構文と静的型付け比率をレポートします。 |
| `scriptgo bindgen [-c scriptgo.json] [--check] [-o dir] <file.ts>...` | コードが使用している外部 npm API サーフェスを抽出し、`--check` で Go バインディングの網羅性を検査します。 |

---

## ディレクトリ構成

| パス | 説明 |
|---|---|
| `gen/` | コンパイラ CLI（`gen/cmd/scriptgo`）および TypeScript → Go コード生成器（`gen/emit`）。 |
| `rt/` | JavaScript コアランタイム（`Array`, `Map`, `Set`, `Record`, `Opt`, `RegExp`, `Bytes`, `JSON`, `Promise`, `Generator`, `Intl`, 協調型イベントループ）。 |
| `rt/node/` | モジュール分割された Node.js 組み込みライブラリ（`fs`, `path`, `os`, `url`, `events`, `util`, `process`, `child_process`, `stream`, `readline`, `tty`, `crypto`, `zlib`, `http`, `fetch`, `buffer`, `perf_hooks`, `worker_threads` 等）。 |
| `examples/` | Node.js 24 との出力一致を検証する 36 本の E2E サンプル。 |
| `scripts/` | 互換性・セルフビルド検証スクリプト（`test-examples.sh`, `tsc-selfbuild.sh`, `tsc-compare.py`, `conformance-check.py`）。 |
| `third_party/typescript-go/` | `microsoft/typescript-go` サブモジュール。 |
| [`PLAN.md`](PLAN.md) / [`TASKS.md`](TASKS.md) | アーキテクチャ設計・実装ロードマップ。 |

---

## テスト

```bash
# コンパイラおよびランタイムの Go ユニットテスト
go test ./gen/... ./rt/...

# Node.js 24 との出力一致テスト（全 36 サンプル）
./scripts/test-examples.sh

# TypeScript コンパイラ（tsc）の Go 変換＆Node.js との比較検証
./scripts/tsc-selfbuild.sh
python3 ./scripts/tsc-compare.py --limit 200   # サンプリング検証（ウォーム時約 12 秒）
python3 ./scripts/tsc-compare.py --limit 0     # 全 5,907 ケース完全検証
```

---

## 関連プロジェクト

- [`pi-scriptgo`](https://github.com/yukkes/pi-scriptgo) — `scriptgo` を用いて Pi Coding Agent（`@earendil-works/pi`）をソース無改変で Go バイナリ化したプロジェクト。
