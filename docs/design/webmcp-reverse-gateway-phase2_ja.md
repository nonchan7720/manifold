# WebMCP Reverse Gateway 次フェーズ計画

Phase 1（pairing + static）の設計は [webmcp-reverse-gateway_ja.md](webmcp-reverse-gateway_ja.md) を正本とする。本書はその後続フェーズの実装計画と、Phase 1 で保留した判断事項をまとめる。

## 現在地とロードマップ

Phase 1 は PR #100 として実装済み。デモページ（@mcp-b/global）と実アプリ（React + insecure context + 遅延初期化）の両方で、ペアリング → タブブリッジ → MCP クライアントからのツール呼び出しまで実環境で検証済み。

```mermaid
flowchart LR
    P1["Phase 1 ✅<br/>pairing + static<br/>拡張ブリッジ<br/>ネイティブ WebMCP 対応"]
    P2a["Phase 2a<br/>remote pairing<br/>(identities プロファイル +<br/>JWT 署名検証)"]
    P2b["Phase 2b<br/>forwardAuth"]
    P3["Phase 3<br/>replica 間フォワード"]
    P1 --> P2a --> P2b --> P3
```

順序の根拠: 2a の identities プロファイルは 2b（forwardAuth のハンドシェイク時導出）と 3（identityKey ベースの所有権管理）の前提になるため最初に実装する。

## Phase 2a: remote pairing

マルチユーザー環境で、エージェントごとの identityKey にペアリングを紐づける。Phase 1 で config 構造のみ受け入れて拒否している `pairing.type: remote` を有効化する。

### identities プロファイルの実装

設計は正本文書の「ユーザー識別（identity プロファイル）」の通り。実装対象は 3 source:

| source | 実装内容 | 主な考慮点 |
| --- | --- | --- |
| `jwt` | Bearer JWT の署名検証（issuer / JWKS / audience）→ claim 抽出 | reverse ではトークンを転送するバックエンドが無く **Manifold が検証の終端**。既存 `/mcp` JWT ミドルウェア（パススルー）とは役割が別物であることをコードでも分離して表現する |
| `header` | ヘッダー値の抽出（`hash: true` で HMAC） | HMAC 鍵は `gateway.encryptKey` から導出。ローテーションするキーへの `hash: true` はドキュメントで禁止 |
| `introspection` | 外部 endpoint への問い合わせ + TTL キャッシュ | singleflight で同一クレデンシャルの問い合わせを併合。endpoint 障害時は「キャッシュがあれば継続、無ければ 503」。**見送り**: introspection endpoint 自体へのクライアント認証（RFC 7662 の Basic / Bearer）は未対応 |

ライブラリ: JWT 検証に `github.com/golang-jwt/jwt/v5 v5.3.1`、JWKS 取得・キャッシュに `github.com/MicahParks/keyfunc/v3 v3.8.1` を直接依存として採用済み（自作はしない）。採用理由: `golang-jwt/jwt/v5` は本 PR 以前から依存グラフ（go.sum）に存在済みで新規の信頼追加が小さく、`keyfunc` は JWKS 取得・自動更新・キャッシュに機能を絞った小さい追加依存で必要十分。`lestrrat-go/jwx` への一本化案は不採用。

### ペアリングのプロファイル対応

```mermaid
sequenceDiagram
    autonumber
    actor User as ユーザー
    participant Agent as AI エージェント
    participant M as Manifold
    participant Ext as 拡張

    Agent->>M: tools/call create_pairing_code (Bearer JWT)
    M->>M: サーバーの identity プロファイルで検証・導出<br/>identityKey = (profile, sub)
    M-->>Agent: コード（identityKey に紐づく）
    Agent-->>User: コードを提示
    User->>Ext: popup にコード入力
    Ext->>M: POST /edge/pair {code}
    M->>M: edge token に (profile, sub) バインディングを追記
    M-->>Ext: edge token
    Note over M: 同じプロファイルの別サーバーは追加ペアリング不要。<br/>別プロファイル初回時は未ペアリングエラー →<br/>create_pairing_code の導線で追加バインディング
```

### 変更箇所

| レイヤー | 変更 |
| --- | --- |
| `pkg/config` | `identities:` セクションの型・バリデーション（jwt は issuer/jwksURL 必須、参照整合性）。`pairing.type: remote` の拒否を解除 |
| `pkg/services`（新設 identity パッケージ） | プロファイル解決器（source 別実装 + キャッシュ）。`IdentityKeyForRequest` の remote 分岐を実装 |
| `pkg/services/edge` | edge token の**複数バインディング**対応（static は固定キー 1 個の縮退ケースとして統合）。未ペアリングプロファイルのエラー導線 |
| `pkg/internal/mcpsrv` | `resolveMCPServer` / ReverseGateway の per-identityKey ルーティング（構造は Phase 1 のまま、キー導出だけ差し替え） |
| 拡張 | 変更ほぼ不要（ペアリングフローは同一）。エラーメッセージの文言確認のみ |

### テスト戦略

- 単体: 各 source の導出（正常 / 検証失敗）。ローテーション跨ぎの安定性は `jwt`（トークン再発行）と `introspection`（クレデンシャル入れ替え）に適用する。`header` はローテーションしない固定値専用（`hash: true` はローテーションしないキーにのみ使う設計のため）で、安定した値からの導出を確認する。加えてバインディング追記、プロファイル間の分離（他人の identityKey に到達できないこと）
- 結合: httptest + 自前 JWKS サーバーで「2 ユーザー × 2 プロファイル」のルーティング分離を検証
- E2E: webmcp-e2e スキルに remote モードのシナリオを追加（Manifold の内蔵 OAuth をトークン発行元に使う）

## Phase 2b: forwardAuth

設計は正本文書の「forwardAuth モード」の通り。2a のプロファイル解決器を WS ハンドシェイクのヘッダーに適用するだけなので、実装量は小さい。

- `edge.auth: forwardAuth` の拒否解除、`edge.identities`（ハンドシェイクから導出を試みるプロファイル列挙）の実装
- first-message `auth` フレームの `token` 省略許可（ハンドシェイクで認証済みのため）
- 検証は Traefik forwardAuth 構成の compose 例を examples に追加して行う
- ドキュメントに信頼境界（前段がクライアント由来ヘッダーを除去する責務、edge への直接到達遮断）を利用者向けに転記

## Phase 3: replica 間フォワード

v1 の「単一 replica またはスティッキー LB 前提」を解除する。

```mermaid
flowchart TB
    Agent["エージェント"] -->|"tools/call<br/>(identityKey=alice)"| R2["replica B<br/>(非所有)"]
    R2 -->|"所有者を照会"| Redis[("Redis<br/>edge:owner:alice → replica A")]
    R2 -->|"内部フォワード<br/>(envelope over pub/sub)"| R1["replica A<br/>(alice の WS を保持)"]
    R1 --> Ext["拡張 (alice)"]
    R1 -->|"応答"| R2 --> Agent
```

- EdgeRegistry インターフェース（Phase 1 で切り出し済み）の Redis 実装を追加: `edge:owner:{identityKey}` を heartbeat 付き TTL で保持、pub/sub チャネルでリクエスト/レスポンスを中継
- 所有 replica のダウン時は所有権 TTL 切れ → 拡張の自動再接続で新 replica が所有権を取得
- フォワード分のレイテンシと、pub/sub のメッセージサイズ上限（大きなツール結果）は実装時に計測して方式を確定する（必要なら中継を Redis Streams か直接 HTTP 内部呼び出しに変更）

## Phase 1 からの持ち越し判断事項

| # | 論点 | 推奨 | 状態 |
| --- | --- | --- | --- |
| 1 | WS チャネル満杯時に MCP フレームを drop する現挙動 | **現状維持**。ブロッキングは単一 binding の詰まりが同一接続の全 binding を止める。呼び出し側は callTimeout で失敗が返る。将来、per-binding のバックプレッシャが必要になったら Phase 3 の中継設計と合わせて再検討 | 承認済み（2026-08-22、現状維持で確定） |
| 2 | jwt プロファイルのフェーズ区分（正本文書が Phase 1 に読める） | **本書で Phase 2a と明確化**（正本文書の識別セクションに「実装は Phase 2a」の注記を追加する） | 本書で解消 |
| 3 | static モード時の bind アドレス（全インターフェース） | **警告もバリデーションも追加しない**。コンテナ/k8s では 0.0.0.0 が正常であり画一的警告は誤検知になる。「static はローカル専用。公開ネットワークに晒さない」を README / 正本文書の static 節に明記する対応のみ | 承認済み（2026-08-22、正本文書 static 節・拡張 README に明記済み） |
| 4 | ペアリングコードの総当たり対策 | remote 実装（2a）に含める: `/edge/pair` に IP 単位（IPv6 は `/64` と `/48`）のレート制限（既存 store ベースの固定窓カウンタ）+ 失敗 N 回でコード無効化。コード空間は現行 8 桁を維持し、5 分 TTL・一回限りと組み合わせて総当たり成立時間 >> TTL を担保 | 2a のスコープに編入 |
| 5 | `edge.pairing.type` の既定値変更（static→remote）の移行影響 | 既存の reverse 構成で `pairing.type` を明示していない場合、`identity` プロファイル未設定だと起動時バリデーションが失敗する。回避策は `pairing.type: static` を明示指定。未リリース機能で既存利用者がいないため、利用者向けドキュメントへの移行注記は不要と判断 | 2a で確定、本書に記載 |
| 6 | `/edge/pair` の IP レート制限が信頼するプロキシの範囲 | 既定は RFC1918 プライベート IP のみ（インターネット越しに送信元 IP を偽装できないため、デプロイ形態を問わず安全）。Cloudflare 配下で運用する場合は `edge.trustCloudflare: true` を明示指定（Cloudflare 公開 IP レンジのスナップショットをコードに保持し、依存ライブラリ `netinternet/remoteaddr` のバージョンアップ時にテストで整合性を検知——レンジが Cloudflare の手を離れてもコード側に残り続ける「stale allowlist」を防ぐ）。ALB/Ingress 等 RFC1918 外の CIDR を使うプロキシは `edge.trustedForwarders` で追加指定 | 2a のスコープに編入 |
| 7 | RFC1918 全体を既定で信頼するのは広すぎるのでは（CodeRabbit 再指摘、review 4999886095） | **対応不要（現状維持）**。同一ネットワーク内の侵害ホストが `X-Forwarded-For` を偽装できる、という指摘自体は成立するが、その脅威モデルへの対処（信頼するプロキシ CIDR をネットワークセグメントごとに限定する等）はネットワーク設計・ゾーニングの責務であり、ゲートウェイである Manifold 側で作り込む運用上の必要性は薄いと判断。現行の「RFC1918 は既定で信頼、Cloudflare/その他は明示オプトイン」を維持する | 却下（2026-08-22） |

## 拡張側の残改善（フェーズ非依存、随時）

- `edgeUrl` の検証: リモートは `wss:` 必須、`ws:` は loopback のみ許可（レビュー指摘 #17）
- `transport.start()` / `send()` 失敗時のクリーンアップ共通化（同 #15）
- 連続 `ready` 受信時の content script sync 直列化（同 #14）
- popup の接続状態ライブ更新（現状は開き直しで反映）
- `host_permissions` の絞り込み（`chrome.permissions.request` による実行時要求）
- ネイティブ WebMCP でツール**削除**が反映されない制約の解消（`@mcp-b/webmcp-ts-sdk` の backfill 仕様依存。上流の改善提案も検討）

## 実装の進め方

1. Phase 2a を「config + identity 解決器」「pairing/edge token の複数バインディング」「ルーティング + 総当たり対策」の 3 PR 程度に分割（すべてテストファースト）
2. 2a 完了時点で webmcp-e2e スキルに remote シナリオを追加し、リグレッション検知を自動化
3. 2b は 2a の直後に小さく。3 は需要（マルチ replica デプロイの具体化）が出た時点で着手
