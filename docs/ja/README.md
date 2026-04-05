# orxtr

[![CI](https://github.com/mssoftjp/orxtr/actions/workflows/ci.yml/badge.svg)](https://github.com/mssoftjp/orxtr/actions/workflows/ci.yml)
![Go](https://img.shields.io/github/go-mod/go-version/mssoftjp/orxtr)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](../../LICENSE)

AIコーディングエージェントのためのローカルCLIオーケストレーター。orxtrはプロバイダーCLI（Codex、Claude Code）をラップし、APIキーではなく既存のサブスクリプションで動作します。フェーズドミッションパイプライン、worktree分離、チェックポイント/ドリフト監視、AI評価、永続化された状態管理を追加することで、マルチステップのAIタスクをターミナルから再現性をもって実行できます。

> **ステータス:** パブリックプレビュー (v0.1.0)。macOS (Apple Silicon)。Copilotはワーカープロバイダーとして限定的に利用可能です。

## なぜ orxtr？

AIコーディングエージェントは単発のタスクには有効ですが、計画・実装・レビュー・修正といった大きな作業では、各ステップを手動で制御し、セッション間でコンテキストを失い、エージェントが正しく動作することを祈るしかありません。

orxtrはワークフロー全体を**ミッション**として一度定義すれば、あとは自動で処理します：

- **サブスクリプションベース** — プロバイダーCLI経由で既存のプランをそのまま利用、APIキーや従量課金は不要
- **マルチフェーズ実行** — 計画、実装、レビュー、修正を一つのフローに連結
- **Worktree分離** — 管理されたgit worktreeで実行し、メインのチェックアウトをクリーンに保持
- **チェックポイントとドリフト検出** — AI評価による定期的な実行中作業の監視
- **トークン・クォータ予算** — 上限に達する前に一時停止するガードレール
- **検証ゲート** — フェーズの終了条件としてテストやリンターを実行
- **永続的な状態管理** — 実行履歴、成果物、ミッション進捗をローカルにセッション間で保持

## 動作要件

- macOS (Apple Silicon)
- git
- 以下のプロバイダーCLIのうち少なくとも1つがインストール・認証済みであること：
  - [Codex](https://github.com/openai/codex) (`codex`)
  - [Claude Code](https://github.com/anthropics/claude-code) (`claude`)
- Go 1.24+（ソースからビルドする場合のみ）

## インストール

### リリースアーカイブから（推奨）

```bash
base="https://github.com/mssoftjp/orxtr/releases/latest/download"
curl -L -O "$base/checksums.txt"
archive="$(awk '/darwin_arm64\\.tar\\.gz$/ {print $2; exit}' checksums.txt)"
curl -L -O "$base/$archive"
shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf "$archive"
mkdir -p "$HOME/.local/bin"
install -m 0755 "${archive%.tar.gz}" "$HOME/.local/bin/orxtr"
orxtr doctor
```

`$HOME/.local/bin` が `PATH` に含まれていることを確認してください：

```bash
export PATH="$HOME/.local/bin:$PATH"
```

### ソースから

```bash
git clone https://github.com/mssoftjp/orxtr.git
cd orxtr
make install
orxtr version
```

## クイックスタート

orxtrをインストールしたら、AIエージェント（CodexまたはClaude Code）に次のように指示してください：

> orxtrでこのタスクを進めてください。まず `orxtr doctor` で環境を確認し、
> `orxtr init` でワークスペースをセットアップしてから、`orxtr reference` を読んでください。
> 以下の作業内容に基づいて `mission.toml` を作成し、検証してからミッションを開始してください。
> 最後にミッションファイルのパスと run id を報告してください。
>
> **目的:** authモジュールのリファクタリング
> **完了条件:** 既存のテストがすべてパスし、新しいセッション管理が導入されていること

エージェントは組み込みリファレンスを読み、ミッションTOMLのフォーマットを理解した上で、ミッションのスキャフォールド・検証・実行を自律的に行います。orxtrはミッションをフェーズドパイプライン（plan → implement → review → fix）として実行し、承認ゲートでの一時停止やチェックポイント・ドリフト検出による監視を行います。

進捗はいつでも `orxtr mission show` や `orxtr mission report` で確認できます。

### 手動でミッションを実行する

ターミナルから直接操作することもできます：

```bash
orxtr doctor
cd your-repo
orxtr init
orxtr mission init --goal "Refactor the auth module" auth.toml
orxtr mission validate auth.toml
orxtr mission start auth.toml
```

### ミッションTOMLの例

`orxtr mission init --goal` はAI支援のドラフト機能で完全なミッションTOMLを生成します。以下は最小限の手書き例です — トークン予算、チェックポイント、ドリフト検出、検証ゲートを含む完全な例は [`docs/reference.md`](../reference/reference.md) を参照してください。

```toml
goal = "Add structured error codes to the API layer."
tasks = ["plan the migration", "implement error codes", "review", "fix"]
done_criteria = ["existing API tests pass", "new error responses include a code field"]
forbidden_actions = ["do not remove existing JSON response fields"]
token_budget_total = 30000000   # 安全上限。実際の使用量はモデルやタスクの複雑さにより変動
on_budget_exhausted = "pause"

[[phases]]
name = "plan"
mode = "inspect"
prompt = """
Inspect current API error handling patterns and response shapes.
Write plan.md with the migration strategy and files to edit.
"""
outputs = ["plan.md"]

[[phases]]
name = "implement"
mode = "mutate"
inputs = ["plan.md"]
prompt = """
Implement the error code migration described in plan.md.
Add the new `code` field alongside existing fields to keep backward compat.
"""
outputs = ["implementation_notes.md"]

[[phases]]
name = "review"
mode = "inspect"
inputs = ["plan.md", "implementation_notes.md"]
prompt = """
Review for backward compatibility regressions, missing test coverage,
and error code consistency across handlers.
"""
outputs = ["review.md"]

[[phases]]
name = "fix"
mode = "mutate"
inputs = ["review.md"]
prompt = "Address the valid review findings."

[[verification_gates]]
name = "tests"
command = "go test ./..."
failure_action = "escalate"
```

## コマンド

| コマンド | 説明 |
|---|---|
| `orxtr doctor` | 環境の診断（プロバイダー、git、認証） |
| `orxtr init` | ワークスペース `.orxtr/` ディレクトリの初期化 |
| `orxtr mission init` | ミッションTOMLのスキャフォールド（AI支援ドラフト対応） |
| `orxtr mission validate` | 実行前のミッションTOML検証 |
| `orxtr mission start` | フェーズドミッションの開始 |
| `orxtr mission status` | ミッション進捗の表示 |
| `orxtr mission show` | フェーズ、成果物、チェックポイントを含む詳細表示 |
| `orxtr mission report` | 人間向けの実行レポート |
| `orxtr mission list` | 最近のミッション一覧 |
| `orxtr mission continue` | 一時停止中のミッションの再開 |
| `orxtr mission approve/reject/skip/abort` | ゲート判定 |
| `orxtr mission promote` | 完了したworktreeミッションの統合 |
| `orxtr mission discard` | ミッションの破棄（ブランチ削除オプション付き） |
| `orxtr mission artifacts` | ミッション成果物の一覧 |
| `orxtr config show` | 有効な設定の表示 |
| `orxtr config edit` | 設定値の更新 |
| `orxtr notify test` | 通知配信のテスト |
| `orxtr sync-native` | プロバイダー固有の指示ファイルへのルール同期 |
| `orxtr reference` | 組み込みオペレーションリファレンスの表示 |
| `orxtr hook` | シェルフックのインストール |
| `orxtr completion` | シェル補完の生成 |

すべてのサブコマンドは `--help` に対応しています。ほとんどのmissionサブコマンドは `--json` で機械可読な出力を返します。TTY上では、`orxtr` および `orxtr mission` を引数なしで実行するとインタラクティブ画面が開きます。

## スクリプト・自動化向け

スクリプトやCIパイプラインからorxtrを統合する場合：

- `--json` フラグで構造化出力を取得: `orxtr mission status --json`、`orxtr mission show --json`、`orxtr mission report --json`
- 終了コードがアクション可能な状態に対応: `0` 成功、`20` 入力待ち、`21` ブロック、`22` リトライ可能、`30` 失敗、`40` 設定エラー
- デタッチ実行では `ui.notify_level` と `ui.notify_command` で完了/失敗時のコールバックを設定
- `orxtr notify test` でミッションを実行せずに通知設定を検証
- 通知アダプターのサンプル: [`scripts/notify-macos.sh`](../../scripts/notify-macos.sh)、[`scripts/notify-ntfy.sh`](../../scripts/notify-ntfy.sh)
- `orxtr reference` で組み込みのオペレーションガイドを表示（インタラクティブ画面からもアクセス可能）

設定、ミッションTOML形式、ランタイム動作を含む完全なリファレンスは [`docs/reference.md`](../reference/reference.md) を参照してください。

## ドキュメント

| ドキュメント | 説明 |
|---|---|
| [リファレンス](../reference/reference.md) | コマンド、設定、ミッションの完全なリファレンス |
| [フェーズドミッション](../phased-missions.md) | ミッションの例とパターン |
| [アーキテクチャ](../architecture.md) | パッケージ構成と依存ルール |
| [コントリビューティング](../../CONTRIBUTING.md) | コントリビューターワークフロー |
| [リリース](../releasing.md) | リリース検証とビルドフラグ |

## 開発

```bash
make build
make test
make cover
```

現在のチェックアウトを `~/.local/bin` にインストール：

```bash
make install
```

プロバイダースモークテストはオプトインで、認証情報が必要です：

```bash
ORXTR_E2E_CODEX=1  go test ./internal/orxtr -run TestE2ECodexWorkflow -count=1
ORXTR_E2E_CLAUDE=1 go test ./internal/orxtr -run TestE2EClaudeWorkflow -count=1
```

## ライセンス

MIT。[`LICENSE`](../../LICENSE) を参照。

---

[English](../../README.md)
