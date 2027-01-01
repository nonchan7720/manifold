# Changelog

## [1.33.2](https://github.com/nonchan7720/manifold/compare/v1.33.1...v1.33.2) (2027-01-01)


### Miscellaneous

* **claude:** PR を stacked PR にするスキル stacked-pr を追加する ([#684](https://github.com/nonchan7720/manifold/issues/684)) ([501c214](https://github.com/nonchan7720/manifold/commit/501c214aa705c457975af7e7d35f71a1628a5ec9))
* **claude:** push 前に差分を見直すスキル pre-push-review を追加する ([#681](https://github.com/nonchan7720/manifold/issues/681)) ([a14919f](https://github.com/nonchan7720/manifold/commit/a14919f3ad5ee60714997757b884e53fc2b3069c))

## [1.33.1](https://github.com/nonchan7720/manifold/compare/v1.33.0...v1.33.1) (2027-01-01)


### Bug Fixes

* **deps:** update go patch dependencies ([#671](https://github.com/nonchan7720/manifold/issues/671)) ([1523d48](https://github.com/nonchan7720/manifold/commit/1523d483f8a10159c255a98572d27764fe896f04))
* **deps:** update module github.com/aws/smithy-go to v1.32.1 ([#674](https://github.com/nonchan7720/manifold/issues/674)) ([68ace02](https://github.com/nonchan7720/manifold/commit/68ace0298e810f59e57eda50e578c054f11aed0c))
* **deps:** update module github.com/go-viper/mapstructure/v2 to v2.6.0 ([#663](https://github.com/nonchan7720/manifold/issues/663)) ([ae443b0](https://github.com/nonchan7720/manifold/commit/ae443b08882661128406a6527391c667bc3b0a9f))
* **openapi:** スキーマの無いメディアタイプと併記されたフォームの値を送る ([#669](https://github.com/nonchan7720/manifold/issues/669)) ([53bd3fa](https://github.com/nonchan7720/manifold/commit/53bd3fa863e1097799df5fe611df9818a574456f))
* **security:** 保存したファイルの ID を、ログとトレースに残さない ([#666](https://github.com/nonchan7720/manifold/issues/666)) ([73a0cd3](https://github.com/nonchan7720/manifold/commit/73a0cd34e6d9701c40d2bb967db966fa0348501e))
* **security:** 保存したファイルの署名付き URL と監査ログの引数にも、ID を残さない ([#678](https://github.com/nonchan7720/manifold/issues/678)) ([2145a59](https://github.com/nonchan7720/manifold/commit/2145a5984195e92ece085d840340a26e5907ece2))


### Miscellaneous

* **deps:** lock file maintenance ([#667](https://github.com/nonchan7720/manifold/issues/667)) ([a5b4d5c](https://github.com/nonchan7720/manifold/commit/a5b4d5cb6a896936bf386646eb82b523c5098f4c))
* **deps:** lock file maintenance ([#668](https://github.com/nonchan7720/manifold/issues/668)) ([90cbcd5](https://github.com/nonchan7720/manifold/commit/90cbcd531efaf5e12a801b8f0f83c2dde7cae44e))
* **deps:** update dependency vite to v8.4.5 ([#670](https://github.com/nonchan7720/manifold/issues/670)) ([7ecf695](https://github.com/nonchan7720/manifold/commit/7ecf695809ae59b1cc1fcdfbb1c09d3bceaf887a))
* **deps:** update dependency vite to v8.4.6 ([#677](https://github.com/nonchan7720/manifold/issues/677)) ([325b9cd](https://github.com/nonchan7720/manifold/commit/325b9cd883868943cac7d5a525c8e0fba8e85cd6))
* **deps:** update golangci/golangci-lint-action action to v10 ([#657](https://github.com/nonchan7720/manifold/issues/657)) ([37f9798](https://github.com/nonchan7720/manifold/commit/37f97983f05fbbd948b198d1e6a63fc7c8e69e5a))
* **deps:** update jdx/mise-action action to v5.7.0 ([#675](https://github.com/nonchan7720/manifold/issues/675)) ([9e6ada2](https://github.com/nonchan7720/manifold/commit/9e6ada2dcedbcb3be7b82cbed578cbfcbfcaa6bc))
* **deps:** update neo4j:5.26.35 docker digest to 1d8d184 ([#656](https://github.com/nonchan7720/manifold/issues/656)) ([672f0a1](https://github.com/nonchan7720/manifold/commit/672f0a1329e28d26dd6d1041327017acf631be3a))
* GitHub Sponsors の支援導線を追加 ([#673](https://github.com/nonchan7720/manifold/issues/673)) ([a57bbe6](https://github.com/nonchan7720/manifold/commit/a57bbe60208d0466075fcbf1f89ddf125f4a2665))
* **main:** release guardrails 1.26.4 ([#492](https://github.com/nonchan7720/manifold/issues/492)) ([dd446ac](https://github.com/nonchan7720/manifold/commit/dd446ac302d1d592ccf39b0bb5f9a31659572a68))
* **main:** release guardrails 1.26.5 ([#672](https://github.com/nonchan7720/manifold/issues/672)) ([ead52af](https://github.com/nonchan7720/manifold/commit/ead52af2643d50c308c3137e9ae35bceb7554a1f))


### Documentation

* **a2a:** url にパスがあるときの Agent Card の取得先を、実際の動作に合わせる ([#676](https://github.com/nonchan7720/manifold/issues/676)) ([8603e57](https://github.com/nonchan7720/manifold/commit/8603e57c26fd2bcfd17f255e65a05fd0b41905df))

## [1.33.0](https://github.com/nonchan7720/manifold/compare/v1.32.1...v1.33.0) (2026-12-27)


### Features

* **gateway:** 呼び出し元を確かめないサーバーへの、Web ページからの要求を拒否する ([#601](https://github.com/nonchan7720/manifold/issues/601)) ([c9d9b78](https://github.com/nonchan7720/manifold/commit/c9d9b788ba0816faeed99913f453b3bcce8cfe23))
* **oauth:** gateway.publicURL で OAuth の URL を固定できるようにする ([#616](https://github.com/nonchan7720/manifold/issues/616)) ([d0f7f31](https://github.com/nonchan7720/manifold/commit/d0f7f3136b15fb5a1e95fe039e46d3abe2b01878))


### Bug Fixes

* **auth:** headers の Authorization で認証するサーバーを OAuth 自動検出の対象から外す ([#586](https://github.com/nonchan7720/manifold/issues/586)) ([bb2b434](https://github.com/nonchan7720/manifold/commit/bb2b43465cb4e5e87fb44936fab32f9f04e1e3d6))
* **authz:** MCP バックエンドの resources/* を認可の判定対象にする ([#591](https://github.com/nonchan7720/manifold/issues/591)) ([da4d9ae](https://github.com/nonchan7720/manifold/commit/da4d9ae54a66c4a11571c2a92226ac6e86524b97))
* **auth:** ログイン中のデータを暗号化し、認可コードを 1 回だけ使えるようにする ([#605](https://github.com/nonchan7720/manifold/issues/605)) ([08c144c](https://github.com/nonchan7720/manifold/commit/08c144c8f871c0919b8aabf561bf05c1deeece58))
* **client:** プロキシ経由でも宛先の内部アドレスを拒否する ([#596](https://github.com/nonchan7720/manifold/issues/596)) ([a894f79](https://github.com/nonchan7720/manifold/commit/a894f79b3137847ef8c8d3b75568c79b1506d256))
* **client:** 固定の資格情報をリダイレクト先の別ホストへ送らない ([#590](https://github.com/nonchan7720/manifold/issues/590)) ([8022b9a](https://github.com/nonchan7720/manifold/commit/8022b9ac34171af97207febafe216b023cabc14a))
* **config:** stdio の env の名前を書いたとおりに渡し、使えない authValue を警告する ([#620](https://github.com/nonchan7720/manifold/issues/620)) ([a675a57](https://github.com/nonchan7720/manifold/commit/a675a57746f0c225664f40505185e786a03e869b))
* **deps:** update go patch dependencies ([#640](https://github.com/nonchan7720/manifold/issues/640)) ([2784294](https://github.com/nonchan7720/manifold/commit/27842948cd8e801f61fa9e484eb001735e918b96))
* **deps:** update module github.com/aws/aws-sdk-go-v2 to v1.51.0 ([#609](https://github.com/nonchan7720/manifold/issues/609)) ([c70012a](https://github.com/nonchan7720/manifold/commit/c70012a788a8b491f72ed5e6b686278d189c6547))
* **deps:** update module github.com/coder/websocket to v1.8.17 ([#648](https://github.com/nonchan7720/manifold/issues/648)) ([b76afb3](https://github.com/nonchan7720/manifold/commit/b76afb33845d2c551536a70d95d80216c5f72e69))
* **deps:** update module github.com/gabriel-vasile/mimetype to v1.4.17 ([#650](https://github.com/nonchan7720/manifold/issues/650)) ([7ee3a16](https://github.com/nonchan7720/manifold/commit/7ee3a16a10b30ed9d66fed181b52e34877788a49))
* **deps:** update webmcp-e2e scripts ([#639](https://github.com/nonchan7720/manifold/issues/639)) ([f83c38d](https://github.com/nonchan7720/manifold/commit/f83c38d980980cc5710f84fcd446ce46763a5c47))
* **edge:** edge token とペアリングコードをストアキーに平文で含めない ([#588](https://github.com/nonchan7720/manifold/issues/588)) ([8311ae6](https://github.com/nonchan7720/manifold/commit/8311ae62a630eaf412402ccb7072d882973740a4))
* **edge:** Web ページからの /edge/* と static reverse への要求を拒否する ([#587](https://github.com/nonchan7720/manifold/issues/587)) ([f2059c4](https://github.com/nonchan7720/manifold/commit/f2059c4537c875578b64219ae52cd7c363116cf1))
* **edge:** 大きなフレームでの切断と、切断時に実行中の呼び出しが待たされる問題を直す ([#595](https://github.com/nonchan7720/manifold/issues/595)) ([5dbff47](https://github.com/nonchan7720/manifold/commit/5dbff47f8f942a44893e41bad4421495aa74cacb))
* **edge:** 拡張のログアウトで edge token を失効させ、接続も切る ([#602](https://github.com/nonchan7720/manifold/issues/602)) ([8ca85be](https://github.com/nonchan7720/manifold/commit/8ca85befceb186bea5d7d45380e2a9ded2ed9e84))
* **edge:** 相手の送り方しだいでメモリやゴルーチンが増え続けるのを防ぐ ([#615](https://github.com/nonchan7720/manifold/issues/615)) ([bcf61f0](https://github.com/nonchan7720/manifold/commit/bcf61f0a0a7a56a04a96e10f0e705fd5171d197f))
* **gateway:** 同時に走る結果の絞り込みと OPA の応答に、メモリの上限を付ける ([#618](https://github.com/nonchan7720/manifold/issues/618)) ([d0035a0](https://github.com/nonchan7720/manifold/commit/d0035a0a8412e3aac0251a0b6f67e8749e604042))
* **gateway:** 検証していない入力や上流の応答で、メモリが際限なく増えないようにする ([#606](https://github.com/nonchan7720/manifold/issues/606)) ([8d55335](https://github.com/nonchan7720/manifold/commit/8d553357fe3ae82ed663b44d6dd2b9fc240f5471))
* **guardrail:** storage に保存するファイルも 100MiB まで検査し、配信時に HTML を開かせない ([#603](https://github.com/nonchan7720/manifold/issues/603)) ([ea1937a](https://github.com/nonchan7720/manifold/commit/ea1937abf1c75dee42ebd47582b18858b83b2186))
* **guardrail:** storage を使わないときの PDF なども検査し、guardrails のエラーに秘匿値を出さない ([#626](https://github.com/nonchan7720/manifold/issues/626)) ([eb2a74b](https://github.com/nonchan7720/manifold/commit/eb2a74b48f5461007d0636568836afd15bb625bd))
* **guardrail:** 空の応答が拒否されるデグレを直し、リリース PR でデグレを自動検出する ([#644](https://github.com/nonchan7720/manifold/issues/644)) ([df7982e](https://github.com/nonchan7720/manifold/commit/df7982eef2a60abc199966337bd1aed21eebec1c))
* **mcp:** https の A2A エージェントへ資格情報を平文で送らず、resources/read を監査ログに残す ([#625](https://github.com/nonchan7720/manifold/issues/625)) ([9010e6d](https://github.com/nonchan7720/manifold/commit/9010e6d9b091d8c9f1eb6256e27ae945caf11ce9))
* **mcpsrv:** 共有セッションの一覧が利用者間で混ざるのを直す ([#599](https://github.com/nonchan7720/manifold/issues/599)) ([8a82515](https://github.com/nonchan7720/manifold/commit/8a825156686471e8d307b66bd8db04cb0e0b8d65))
* **mcpsrv:** 外部から来た spec や応答での panic でプロセスが落ちないようにする ([#589](https://github.com/nonchan7720/manifold/issues/589)) ([c167f35](https://github.com/nonchan7720/manifold/commit/c167f35e4a387fc106f9695a8a232e75c7e9bd95))
* **oauth:** OAuth のエンドポイントの応答を仕様に合わせる ([#619](https://github.com/nonchan7720/manifold/issues/619)) ([6f0dbd5](https://github.com/nonchan7720/manifold/commit/6f0dbd5ee7992cf146931271d6fd015d960ed46f))
* **openapi:** "+json" などのリクエストボディと、host の無い Swagger 2.x の basePath を読む ([#623](https://github.com/nonchan7720/manifold/issues/623)) ([aa43ffb](https://github.com/nonchan7720/manifold/commit/aa43ffb83b239be7fa90e744cc5e4f345e809da5))
* **openapi:** http(s) で取得した spec にローカルファイルの $ref を解決させない ([#593](https://github.com/nonchan7720/manifold/issues/593)) ([b040725](https://github.com/nonchan7720/manifold/commit/b040725bc4850831a8b083a6663f927a3106b470))
* **openapi:** tools.file と structuredContent の値が書き換わらないようにする ([#624](https://github.com/nonchan7720/manifold/issues/624)) ([e67b75f](https://github.com/nonchan7720/manifold/commit/e67b75f16a84256f76f1829192c019dd45a350a1))
* **openapi:** バイナリの応答を base64 に 2 回変換しない ([#622](https://github.com/nonchan7720/manifold/issues/622)) ([c038c65](https://github.com/nonchan7720/manifold/commit/c038c65508fefe857060a2a1c1c67cf6a70869e4))
* **openapi:** パス・ヘッダー・Cookie のパラメータを spec どおりに扱う ([#617](https://github.com/nonchan7720/manifold/issues/617)) ([729d925](https://github.com/nonchan7720/manifold/commit/729d9258f9c2b5b3bd56de8b04708e95bc334f26))
* **openapi:** 再取得した spec が、資格情報の送り先を別のホストへ変えられないようにする ([#604](https://github.com/nonchan7720/manifold/issues/604)) ([93227af](https://github.com/nonchan7720/manifold/commit/93227af62b7c45e6d607e8bacd651db4cae7e83b))
* **security:** storage なしで返す画像の二重 base64 を直し、PDF なども検査する ([#634](https://github.com/nonchan7720/manifold/issues/634)) ([27fd156](https://github.com/nonchan7720/manifold/commit/27fd156c21d25d4ac6728aba8ad321a39f41e3c9))
* **security:** リリース前の見直しで見つかった、ファイル検査のすり抜けと誤拒否などを直す ([#633](https://github.com/nonchan7720/manifold/issues/633)) ([e4c9d47](https://github.com/nonchan7720/manifold/commit/e4c9d47e1cd616e91d600e425f37d33107b418a4))
* **security:** 別ホストへのリダイレクトで Referer を送らない ([#659](https://github.com/nonchan7720/manifold/issues/659)) ([efce0d1](https://github.com/nonchan7720/manifold/commit/efce0d1ae6cf875e3c4e3b19e6ef984799ee80f5))
* **security:** 認可の効く API の取り違え、過大なスコープ、秘匿値の漏れを塞ぐ ([#638](https://github.com/nonchan7720/manifold/issues/638)) ([14e0069](https://github.com/nonchan7720/manifold/commit/14e0069042a69d0b9a7211c6f1a016e362bd5f11))
* **security:** 資格情報と検査中の本文を、別のホストやサーバーへ渡さない ([#636](https://github.com/nonchan7720/manifold/issues/636)) ([dbb2bec](https://github.com/nonchan7720/manifold/commit/dbb2becb8b5bee1960a1b87f122e124c128712a8))
* **telemetry:** トレースの URL 属性から認可コードや state を取り除く ([#592](https://github.com/nonchan7720/manifold/issues/592)) ([d01138a](https://github.com/nonchan7720/manifold/commit/d01138a584aa7efb809760b064e9dcf8ab1937c9))
* **telemetry:** 設定した URL のパスとクエリを、トレースとログで伏せる ([#621](https://github.com/nonchan7720/manifold/issues/621)) ([ef9a3d2](https://github.com/nonchan7720/manifold/commit/ef9a3d2539539e041e2087204bbafeeb6dd3cf7b))
* 下流への応答から接続先の URL と利用者ごとの結果が漏れないようにする ([#610](https://github.com/nonchan7720/manifold/issues/610)) ([5539593](https://github.com/nonchan7720/manifold/commit/553959314026bab5879818bca5ca493c8c6c10b2))


### Miscellaneous

* **deps:** update actions/create-github-app-token action to v3.5.0 ([#653](https://github.com/nonchan7720/manifold/issues/653)) ([fe8dcb9](https://github.com/nonchan7720/manifold/commit/fe8dcb961e65f1de9e980e6fe88b0edb9727ad09))
* **deps:** update dependency typescript to v7.1.2 ([#641](https://github.com/nonchan7720/manifold/issues/641)) ([c550b24](https://github.com/nonchan7720/manifold/commit/c550b24883ba877c0267a4dd71f5b8998f4420cd))
* **deps:** update dependency vite to v8.4.4 ([#598](https://github.com/nonchan7720/manifold/issues/598)) ([6e19d13](https://github.com/nonchan7720/manifold/commit/6e19d13a9405067d35381c1e526dd9e9fca3cb8d))
* **deps:** update golang:1.27.5-trixie docker digest to 9e90ede ([#661](https://github.com/nonchan7720/manifold/issues/661)) ([643b6b0](https://github.com/nonchan7720/manifold/commit/643b6b05bafe2c37e08aa9917def31ca9c5b30cf))
* **deps:** update googleapis/release-please-action action to v5.0.4 ([#652](https://github.com/nonchan7720/manifold/issues/652)) ([76e432e](https://github.com/nonchan7720/manifold/commit/76e432eb8d2e9c8da94378e1f50bb6e700dac8cd))
* **deps:** update grafana/otel-lgtm docker tag to v0.44.0 ([#649](https://github.com/nonchan7720/manifold/issues/649)) ([f96b84d](https://github.com/nonchan7720/manifold/commit/f96b84d9ade780011c17947da2bcde14860b9b45))
* **deps:** update kubernetes e2e ([#651](https://github.com/nonchan7720/manifold/issues/651)) ([afd1fa5](https://github.com/nonchan7720/manifold/commit/afd1fa54bb34de217056e7039bd733a7625cce2a))
* **deps:** 拡張の開発用ツールの、脆弱性のある推移的依存を修正版で上書きする ([#642](https://github.com/nonchan7720/manifold/issues/642)) ([a481946](https://github.com/nonchan7720/manifold/commit/a481946813ed8178c9852f74f6c78cce62266061))


### Documentation

* ガードレールの新しい版が未リリースの間の、アップグレードの案内を直す ([#635](https://github.com/nonchan7720/manifold/issues/635)) ([378758c](https://github.com/nonchan7720/manifold/commit/378758c464c53dd831519404f15a180e7054c1aa))


### Code Refactoring

* 重複した処理をまとめ、残っていた lint の警告を直す ([#658](https://github.com/nonchan7720/manifold/issues/658)) ([49f19b2](https://github.com/nonchan7720/manifold/commit/49f19b27842752bc8eb518264556d7335a96bd32))

## [1.32.1](https://github.com/nonchan7720/manifold/compare/v1.32.0...v1.32.1) (2026-12-23)


### Bug Fixes

* **deps:** update go patch dependencies ([#608](https://github.com/nonchan7720/manifold/issues/608)) ([86ee7fd](https://github.com/nonchan7720/manifold/commit/86ee7fd4611b8f079b4bd6ad4366611b24499de1))
* **openapi:** query パラメータを style / explode に従って送る ([#611](https://github.com/nonchan7720/manifold/issues/611)) ([f699896](https://github.com/nonchan7720/manifold/commit/f6998960cf3492a66bc964bfff9e200b33ffda2a))
* **openapi:** 大きな整数の引数を指数表記や丸めた値で送らない ([#614](https://github.com/nonchan7720/manifold/issues/614)) ([7002824](https://github.com/nonchan7720/manifold/commit/700282434d79c770a1df9a44fd01d8fffb5f4cf5))


### Miscellaneous

* **deps:** update aws-actions/configure-aws-credentials action to v6.3.3 ([#597](https://github.com/nonchan7720/manifold/issues/597)) ([089e221](https://github.com/nonchan7720/manifold/commit/089e22131abf5a2cbf3b7a7e0b8801b641677748))
* **deps:** update jdx/mise-action action to v5.6.2 ([#612](https://github.com/nonchan7720/manifold/issues/612)) ([731a9f1](https://github.com/nonchan7720/manifold/commit/731a9f1b1f55df8fcc6400f65479fc0eb5f7a5ae))

## [1.32.0](https://github.com/nonchan7720/manifold/compare/v1.31.0...v1.32.0) (2026-12-22)


### Features

* MCP バックエンドと A2A エージェントのツールの summary を標準のフィールドから埋める ([#581](https://github.com/nonchan7720/manifold/issues/581)) ([850ec5b](https://github.com/nonchan7720/manifold/commit/850ec5b96de5c12922fd54e220e2cb06a4c7013a))
* **tools:** tools.overrides でツールの summary を上書きできるようにする ([#584](https://github.com/nonchan7720/manifold/issues/584)) ([837ebd6](https://github.com/nonchan7720/manifold/commit/837ebd69bed58f7978043dade23f8efe8be1e9f2))


### Bug Fixes

* **auth:** OAuth 自動検出の結果を共有の設定へ書き込むデータ競合を解消する ([#574](https://github.com/nonchan7720/manifold/issues/574)) ([52c61ae](https://github.com/nonchan7720/manifold/commit/52c61ae8bbf710373f8933b4436884b1c3aa432c))
* **deps:** update [@mcp-b](https://github.com/mcp-b) to v7.1.2 ([#578](https://github.com/nonchan7720/manifold/issues/578)) ([d390295](https://github.com/nonchan7720/manifold/commit/d39029532bcd1ac7904a42e8a2bd433a1e0bac80))
* **deps:** update go minor dependencies ([#585](https://github.com/nonchan7720/manifold/issues/585)) ([591aeb5](https://github.com/nonchan7720/manifold/commit/591aeb5576684cb8a50a591630c59bdfcc8ef08b))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.6.7 ([#583](https://github.com/nonchan7720/manifold/issues/583)) ([8d7f673](https://github.com/nonchan7720/manifold/commit/8d7f67388d7c7175bef48052f0f9590f53b94011))
* **deps:** update module github.com/oasdiff/oasdiff to v1.44.0 ([#579](https://github.com/nonchan7720/manifold/issues/579)) ([e757f15](https://github.com/nonchan7720/manifold/commit/e757f150e6a0b998b762df67e850608c7b13a4e0))


### Miscellaneous

* **deps:** update dependency github:nonchan7720/depgraph to v0.1.17 ([#571](https://github.com/nonchan7720/manifold/issues/571)) ([6880e8d](https://github.com/nonchan7720/manifold/commit/6880e8d242f004e69d23cbf11ee0d7593a8ef467))
* **deps:** update dependency jsdom to v31.3.0 ([#576](https://github.com/nonchan7720/manifold/issues/576)) ([b793c68](https://github.com/nonchan7720/manifold/commit/b793c68b33ad5e9777f838b20c5205adc951f886))
* **deps:** update dependency vite to v8.4.3 ([#580](https://github.com/nonchan7720/manifold/issues/580)) ([4e2e223](https://github.com/nonchan7720/manifold/commit/4e2e2236061416660cc8c4a36cebd4d1467e2b4a))
* **deps:** update googleapis/release-please-action action to v5.0.3 ([#582](https://github.com/nonchan7720/manifold/issues/582)) ([1c6218d](https://github.com/nonchan7720/manifold/commit/1c6218dddaef7bc4f3b51a76b9b653f508e60398))
* **deps:** update jdx/mise-action action to v5.6.1 ([#577](https://github.com/nonchan7720/manifold/issues/577)) ([4badf77](https://github.com/nonchan7720/manifold/commit/4badf77e57e666ece1757f85700a5191b3041fe0))

## [1.31.0](https://github.com/nonchan7720/manifold/compare/v1.30.0...v1.31.0) (2026-12-19)


### Features

* **authz:** /mcp/list の server 指定時にカタログ判定の input へ server を渡す ([#572](https://github.com/nonchan7720/manifold/issues/572)) ([55bba7f](https://github.com/nonchan7720/manifold/commit/55bba7f792dd8c7c7cb5d641c8236ea3d1330fc9))


### Bug Fixes

* **mcp:** /mcp/list で呼び出し元の認証が要るサーバーを扱えるようにする ([#569](https://github.com/nonchan7720/manifold/issues/569)) ([e501665](https://github.com/nonchan7720/manifold/commit/e5016651b433b815cbe2e12edd197786c3c7d270))

## [1.30.0](https://github.com/nonchan7720/manifold/compare/v1.29.0...v1.30.0) (2026-12-19)


### Features

* **mcp:** http バックエンドに呼び出し元トークンを転送する forwardCallerToken を追加 ([#568](https://github.com/nonchan7720/manifold/issues/568)) ([ce2de0b](https://github.com/nonchan7720/manifold/commit/ce2de0b79d2b181cff7a35307884e890ffdfd5e6))
* **metrics:** ship tools/call metrics to a queue service asynchronously ([#227](https://github.com/nonchan7720/manifold/issues/227)) ([004e08f](https://github.com/nonchan7720/manifold/commit/004e08f146072e6822da24a11fdb1fac15932558))
* **openapi:** OpenAPI バックエンドへの tools/call のタイムアウトを callTimeout で設定できるようにする ([#560](https://github.com/nonchan7720/manifold/issues/560)) ([3a1f387](https://github.com/nonchan7720/manifold/commit/3a1f3872b3de67fc8a92aeaf72f8c2615c8c169c))


### Bug Fixes

* **deps:** update [@mcp-b](https://github.com/mcp-b) to v7 ([#521](https://github.com/nonchan7720/manifold/issues/521)) ([55ce56b](https://github.com/nonchan7720/manifold/commit/55ce56b5b985cc3a973d12d04ec1a225662debed))
* **deps:** update dependency playwright to v1.66.0 ([#563](https://github.com/nonchan7720/manifold/issues/563)) ([1d6949d](https://github.com/nonchan7720/manifold/commit/1d6949d090b9e00a72c74da7592a386cb1dda560))
* **deps:** update go minor dependencies ([#555](https://github.com/nonchan7720/manifold/issues/555)) ([6de5dd1](https://github.com/nonchan7720/manifold/commit/6de5dd15f42528e9f0ee656bcdc23b340a6a0296))
* **deps:** update go patch dependencies ([#550](https://github.com/nonchan7720/manifold/issues/550)) ([7e72b09](https://github.com/nonchan7720/manifold/commit/7e72b09d24eb29404448c9e38de6012186bdf634))
* **deps:** update go patch dependencies ([#553](https://github.com/nonchan7720/manifold/issues/553)) ([4402b38](https://github.com/nonchan7720/manifold/commit/4402b385b5e204867932974ace7edc43ef2b5aed))
* **deps:** update go patch dependencies ([#562](https://github.com/nonchan7720/manifold/issues/562)) ([9d76a70](https://github.com/nonchan7720/manifold/commit/9d76a709760d4fd329b645104d451c325e1a1f70))
* **deps:** update module github.com/aws/aws-sdk-go-v2/service/sqs to v1.53.3 ([#545](https://github.com/nonchan7720/manifold/issues/545)) ([b60954b](https://github.com/nonchan7720/manifold/commit/b60954b34fccb1db490178255cb1dcacf4ecda81))
* **deps:** update module golang.org/x/net to v0.65.0 ([#556](https://github.com/nonchan7720/manifold/issues/556)) ([3b7d394](https://github.com/nonchan7720/manifold/commit/3b7d394eb7d93199584d6e9a73815441ce89779d))
* **openapi:** 上流の 4xx/5xx を tools/call の isError として返す ([#561](https://github.com/nonchan7720/manifold/issues/561)) ([32d2dd6](https://github.com/nonchan7720/manifold/commit/32d2dd674a87e00757d04a4d2bceb75c61c323dc))


### Miscellaneous

* **deps:** update aws-actions/amazon-ecr-login action to v2.2.1 ([#566](https://github.com/nonchan7720/manifold/issues/566)) ([966555c](https://github.com/nonchan7720/manifold/commit/966555c04e6fbffe7e6b75625cf7457ebde0af0c))
* **deps:** update dependency buf to v1.76.0 ([#542](https://github.com/nonchan7720/manifold/issues/542)) ([57da9fd](https://github.com/nonchan7720/manifold/commit/57da9fd80cbfe275d22e8cddddcab4e6718efa5c))
* **deps:** update dependency github:nonchan7720/depgraph to v0.1.15 ([#547](https://github.com/nonchan7720/manifold/issues/547)) ([4bd8373](https://github.com/nonchan7720/manifold/commit/4bd83732709a41823f621879ef66161ba12a2e83))
* **deps:** update dependency github:nonchan7720/depgraph to v0.1.16 ([#551](https://github.com/nonchan7720/manifold/issues/551)) ([4fd8e18](https://github.com/nonchan7720/manifold/commit/4fd8e1848e1a6da5177e4fd7cb0ada568991e0c3))
* **deps:** update dependency golangci-lint to v2.16.0 ([#554](https://github.com/nonchan7720/manifold/issues/554)) ([1260e3a](https://github.com/nonchan7720/manifold/commit/1260e3aa4d16ffebd49258c1f3fb8b6bedd536f1))
* **deps:** update dependency jsdom to v31 ([#407](https://github.com/nonchan7720/manifold/issues/407)) ([7fcb6b8](https://github.com/nonchan7720/manifold/commit/7fcb6b867d63af0d83fffe06af03e95fdd5100fc))
* **deps:** update dependency vite to v8.4.2 ([#544](https://github.com/nonchan7720/manifold/issues/544)) ([59d81c4](https://github.com/nonchan7720/manifold/commit/59d81c4ef1c4784b1dfe9cb5214c2e8631df45ab))
* **deps:** update golang:1.27.5-trixie docker digest to 0927a69 ([#564](https://github.com/nonchan7720/manifold/issues/564)) ([b9172ec](https://github.com/nonchan7720/manifold/commit/b9172ec97264db1dc07a0807c1262fd70d9106f9))
* **deps:** update googleapis/release-please-action action to v5.0.1 ([#548](https://github.com/nonchan7720/manifold/issues/548)) ([a2e019c](https://github.com/nonchan7720/manifold/commit/a2e019c23163e7ccf5602a91490935a3874b0c00))
* **deps:** update googleapis/release-please-action action to v5.0.2 ([#552](https://github.com/nonchan7720/manifold/issues/552)) ([74e6577](https://github.com/nonchan7720/manifold/commit/74e65777bd8f8bb7ac65535fef3252c0c5d82a99))
* **deps:** update grafana/otel-lgtm docker tag to v0.43.0 ([#565](https://github.com/nonchan7720/manifold/issues/565)) ([834f379](https://github.com/nonchan7720/manifold/commit/834f379ada6d24ccbf7e019032956ad6a6258e42))
* **deps:** update jdx/mise-action action to v5.6.0 ([#543](https://github.com/nonchan7720/manifold/issues/543)) ([c4e72f5](https://github.com/nonchan7720/manifold/commit/c4e72f563deb72b7b89a864463a3f09aa76999ad))
* **deps:** update neo4j docker tag to v5.26.35 ([#549](https://github.com/nonchan7720/manifold/issues/549)) ([68237ca](https://github.com/nonchan7720/manifold/commit/68237caf164f3522ea167b545fe45b7638698dd2))

## [1.29.0](https://github.com/nonchan7720/manifold/compare/v1.28.1...v1.29.0) (2026-12-14)


### Features

* **openapi:** 展開数の上限到達を Warn ログに出し、混在する oneOf のファイル判定を直す ([#537](https://github.com/nonchan7720/manifold/issues/537)) ([72b0de9](https://github.com/nonchan7720/manifold/commit/72b0de971d4fb7aba1dde10a15b23c5c5a83a954))
* operationId ごとに summary / description を上書きできる tools.operationOverrides を追加 ([#538](https://github.com/nonchan7720/manifold/issues/538)) ([64abdc2](https://github.com/nonchan7720/manifold/commit/64abdc28de79edb66de12e03e986f6a7cea77ddf))
* **redis:** TLS 対応としてカスタムの CA、クライアント証明書、サーバー名を設定できるようにする ([#517](https://github.com/nonchan7720/manifold/issues/517)) ([ebf2599](https://github.com/nonchan7720/manifold/commit/ebf25996432125dea85bbe0bf49534cf5018a610))


### Bug Fixes

* binary フィールドの URL 化と reverse の callTimeout を直す ([#519](https://github.com/nonchan7720/manifold/issues/519)) ([f417f3a](https://github.com/nonchan7720/manifold/commit/f417f3a2f61d94c00d647fd2f982cd234e129686))
* CIMD の Cache-Control で max-age の後ろにある no-store / no-cache を無視しない ([cf9b596](https://github.com/nonchan7720/manifold/commit/cf9b596506809454177c1608c7a106acf5fe7a46))
* **deps:** Go を 1.27.5 に上げて標準ライブラリの脆弱性を直す ([#526](https://github.com/nonchan7720/manifold/issues/526)) ([5f4e4f5](https://github.com/nonchan7720/manifold/commit/5f4e4f5adf0f82cefffcf1c623519a5b427206d1))
* **deps:** update go patch dependencies ([#539](https://github.com/nonchan7720/manifold/issues/539)) ([45fd50d](https://github.com/nonchan7720/manifold/commit/45fd50ddd6557d62c6cb6cfbf94d4d7b0e3336bf))
* **deps:** update go patch dependencies ([#540](https://github.com/nonchan7720/manifold/issues/540)) ([14d0fa4](https://github.com/nonchan7720/manifold/commit/14d0fa44c04dddae356fef0dab66b425e9f6f35a))
* **deps:** update module github.com/oasdiff/oasdiff to v1.42.0 ([#503](https://github.com/nonchan7720/manifold/issues/503)) ([ccd5298](https://github.com/nonchan7720/manifold/commit/ccd52989c38b2189cb2f6e3d88813c7c3bdb4512))
* **deps:** update module go.opentelemetry.io/contrib/bridges/otelslog to v0.21.1 ([#532](https://github.com/nonchan7720/manifold/issues/532)) ([c4f750a](https://github.com/nonchan7720/manifold/commit/c4f750af55eeda8dd78a1eddeaa0ff79f9cef292))
* **deps:** update module golang.org/x/net to v0.64.0 [security] ([#524](https://github.com/nonchan7720/manifold/issues/524)) ([1ef4b8e](https://github.com/nonchan7720/manifold/commit/1ef4b8e24bce1ff0afff3421183fceb6dd1bfcd1))
* **deps:** update opentelemetry ([#525](https://github.com/nonchan7720/manifold/issues/525)) ([ffdab9f](https://github.com/nonchan7720/manifold/commit/ffdab9f600623ce5ada2560e379f5d855aebe4b2))
* OpenAPI / Swagger で headers の Authorization より呼び出し元のトークンを常に優先する ([cf9b596](https://github.com/nonchan7720/manifold/commit/cf9b596506809454177c1608c7a106acf5fe7a46))
* OpenAPI モードのサーバーでツールが 0 個でも tools capability を広告する ([cf9b596](https://github.com/nonchan7720/manifold/commit/cf9b596506809454177c1608c7a106acf5fe7a46))
* プロンプト監査で見つかった古い記述とツール説明を直す ([#522](https://github.com/nonchan7720/manifold/issues/522)) ([23d861a](https://github.com/nonchan7720/manifold/commit/23d861aa0f90ce16e6fbf24d6ea70e8b7fc752d2))
* 同じ定義を共有する spec で入力スキーマの組み立てが指数的に増える不具合を直す ([#523](https://github.com/nonchan7720/manifold/issues/523)) ([5ae3745](https://github.com/nonchan7720/manifold/commit/5ae3745120f6edfa2776e991454b1dad9aa56087))


### Miscellaneous

* **deps:** lock file maintenance ([#449](https://github.com/nonchan7720/manifold/issues/449)) ([247ba55](https://github.com/nonchan7720/manifold/commit/247ba556967bf502c2228d9efd2d3935088c0b31))
* **deps:** lock file maintenance ([#536](https://github.com/nonchan7720/manifold/issues/536)) ([d58c514](https://github.com/nonchan7720/manifold/commit/d58c5142c676cf912ea1c92303fb3e9010255cf5))
* **deps:** update dependency @types/chrome to v0.3.10 ([#531](https://github.com/nonchan7720/manifold/issues/531)) ([166a2ca](https://github.com/nonchan7720/manifold/commit/166a2cadc57c2b41176da490de2f830455abb490))
* **deps:** update dependency vite to v8.4.1 ([#510](https://github.com/nonchan7720/manifold/issues/510)) ([e287363](https://github.com/nonchan7720/manifold/commit/e2873637788ef6f609ef5ebe398b1bf2906e6516))
* **deps:** update docker/dockerfile:1 docker digest to 572cebb ([#467](https://github.com/nonchan7720/manifold/issues/467)) ([0b06e56](https://github.com/nonchan7720/manifold/commit/0b06e5625b8308a71d06bdc99b525fc1c47a62f9))
* **deps:** update grafana/otel-lgtm docker tag to v0.42.0 ([#528](https://github.com/nonchan7720/manifold/issues/528)) ([f63b67f](https://github.com/nonchan7720/manifold/commit/f63b67f48c507ceb379f518111c63e6111555e89))
* **deps:** update neo4j docker tag to v5.26.34 ([#513](https://github.com/nonchan7720/manifold/issues/513)) ([bb520f5](https://github.com/nonchan7720/manifold/commit/bb520f5bd91af38d022e1914416960ae7e2bee0e))


### Documentation

* README をトピック別のドキュメントに分割して整理する ([#527](https://github.com/nonchan7720/manifold/issues/527)) ([8d62186](https://github.com/nonchan7720/manifold/commit/8d621868b0852dffba45ea66926c9361d982d41a))


### Code Refactoring

* **openapi:** 使われていない schemaContainsBinary を削除し、manifold-guardrail のバージョン表記を直す ([#410](https://github.com/nonchan7720/manifold/issues/410)) ([7443fb2](https://github.com/nonchan7720/manifold/commit/7443fb2e113d3eead405e2307a28d484c0ea479e))

## [1.28.1](https://github.com/nonchan7720/manifold/compare/v1.28.0...v1.28.1) (2026-12-09)


### Bug Fixes

* **deps:** update dependency playwright to v1.65.2 ([#508](https://github.com/nonchan7720/manifold/issues/508)) ([b5f91cf](https://github.com/nonchan7720/manifold/commit/b5f91cff4498c182361f4ac4c620a02466dad335))
* **deps:** update go patch dependencies ([#506](https://github.com/nonchan7720/manifold/issues/506)) ([0e04dda](https://github.com/nonchan7720/manifold/commit/0e04dda217c7c0656b6920144153dab1c8079916))
* **deps:** update go patch dependencies ([#515](https://github.com/nonchan7720/manifold/issues/515)) ([ffb83b7](https://github.com/nonchan7720/manifold/commit/ffb83b7582f96b67f29be8626b00c21e2024a5d1))
* **redis:** go-redis を v9.24.1 に上げ、url の解析エラーと tls の無視を直す ([#516](https://github.com/nonchan7720/manifold/issues/516)) ([50ad40b](https://github.com/nonchan7720/manifold/commit/50ad40b6c245cf7682f251f3f43202d56632d4a7))


### Miscellaneous

* **deps:** update jdx/mise-action action to v5.5.0 ([#509](https://github.com/nonchan7720/manifold/issues/509)) ([302dd7e](https://github.com/nonchan7720/manifold/commit/302dd7e1fcde0af1dd8f921b5f2797aabb709fc2))

## [1.28.0](https://github.com/nonchan7720/manifold/compare/v1.27.2...v1.28.0) (2026-12-08)


### Features

* **jmespath:** 作業量とメモリに上限のある JMESPath の評価器を追加する ([#474](https://github.com/nonchan7720/manifold/issues/474)) ([c7ca95b](https://github.com/nonchan7720/manifold/commit/c7ca95bfb255ca00f05e82b6744e9de5e13373fe))
* **mcpsrv:** ツールの結果を JMESPath で絞り込めるようにする（tools.resultFilter） ([#465](https://github.com/nonchan7720/manifold/issues/465)) ([6e88fb6](https://github.com/nonchan7720/manifold/commit/6e88fb65fc3b41ff90bf7543e86838e450eb3103))
* **mcp:** スキーマから結果のフィールド一覧を作る resultshape を追加する ([#475](https://github.com/nonchan7720/manifold/issues/475)) ([43e2ac4](https://github.com/nonchan7720/manifold/commit/43e2ac427b8e6f9c03f5ee7baf3ed503e5b5cb78))


### Bug Fixes

* **deps:** update go minor dependencies ([#489](https://github.com/nonchan7720/manifold/issues/489)) ([82349b6](https://github.com/nonchan7720/manifold/commit/82349b6d8e0c8511d12ff511f33065c57f7d5ee0))
* **deps:** update go minor dependencies ([#504](https://github.com/nonchan7720/manifold/issues/504)) ([f99c8bc](https://github.com/nonchan7720/manifold/commit/f99c8bc1822fe33b48eb457f1845f31f617930e9))
* **deps:** update go patch dependencies ([#491](https://github.com/nonchan7720/manifold/issues/491)) ([632eeac](https://github.com/nonchan7720/manifold/commit/632eeac19cef2b2c8b045aa2d888e4f794fe756b))
* **deps:** update go patch dependencies ([#496](https://github.com/nonchan7720/manifold/issues/496)) ([c79b245](https://github.com/nonchan7720/manifold/commit/c79b245859b013e5b33ad1c0dc753472dbdef79e))
* **deps:** update go patch dependencies ([#502](https://github.com/nonchan7720/manifold/issues/502)) ([a010447](https://github.com/nonchan7720/manifold/commit/a010447bdb7058e05c256e1a0a330467e3e93d68))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.5.12 ([#486](https://github.com/nonchan7720/manifold/issues/486)) ([ffaf047](https://github.com/nonchan7720/manifold/commit/ffaf047f564ee7f62f76a195a650107c4b939454))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.5.15 ([#498](https://github.com/nonchan7720/manifold/issues/498)) ([15b2ac6](https://github.com/nonchan7720/manifold/commit/15b2ac6ca8ea58ded3040f387017a4e2b0c73dfc))
* **deps:** update module github.com/aws/aws-sdk-go-v2/service/s3 to v1.117.0 ([#499](https://github.com/nonchan7720/manifold/issues/499)) ([f6c77cf](https://github.com/nonchan7720/manifold/commit/f6c77cf6ecb7598c008ca7b4d5f35e1a9b6e119a))


### Miscellaneous

* depgraph を v0.1.14 に更新し、gate.yaml で stop_review を有効にする ([#473](https://github.com/nonchan7720/manifold/issues/473)) ([452f4ca](https://github.com/nonchan7720/manifold/commit/452f4ca430072e701d3e3765f4d8c7f5e64a7a09))
* **deps:** JS 依存の High / Critical 脆弱性を解消する ([#505](https://github.com/nonchan7720/manifold/issues/505)) ([382e19f](https://github.com/nonchan7720/manifold/commit/382e19f78ccddfa02aa910a5cf06d86ad473225e))
* **deps:** lock file maintenance ([#478](https://github.com/nonchan7720/manifold/issues/478)) ([8bc3672](https://github.com/nonchan7720/manifold/commit/8bc36723778d3ac186d47b19c12fe1304659d324))
* **deps:** update amannn/action-semantic-pull-request action to v6.1.4 ([#483](https://github.com/nonchan7720/manifold/issues/483)) ([7c0c89c](https://github.com/nonchan7720/manifold/commit/7c0c89c0451c4213a2c6bd7d3f2cd349c0322e65))
* **deps:** update aws-actions/configure-aws-credentials action to v6.3.1 ([#490](https://github.com/nonchan7720/manifold/issues/490)) ([843aa38](https://github.com/nonchan7720/manifold/commit/843aa38c5a15e2caa3731e3c8cdd52a8408057fe))
* **deps:** update aws-actions/configure-aws-credentials action to v6.3.2 ([#500](https://github.com/nonchan7720/manifold/issues/500)) ([579fd0a](https://github.com/nonchan7720/manifold/commit/579fd0aa16de7e975bb5d6866545394a216dab08))
* **deps:** update dependency @types/chrome to v0.3.8 ([#484](https://github.com/nonchan7720/manifold/issues/484)) ([3e4d304](https://github.com/nonchan7720/manifold/commit/3e4d3040ebef22d443868c42c461042d7381ba60))
* **deps:** update dependency @types/chrome to v0.3.9 ([#495](https://github.com/nonchan7720/manifold/issues/495)) ([45756ca](https://github.com/nonchan7720/manifold/commit/45756cac96055c927032db982c8d66f540cb6056))
* **deps:** update dependency jose to v6.2.19 ([#501](https://github.com/nonchan7720/manifold/issues/501)) ([6f589d1](https://github.com/nonchan7720/manifold/commit/6f589d13252c515f134904cb838bf0bacb5ae0e3))
* **deps:** update dependency vite to v8.4.0 ([#493](https://github.com/nonchan7720/manifold/issues/493)) ([c8deeb2](https://github.com/nonchan7720/manifold/commit/c8deeb2c62668cdafb976bef2a85d264c2f1d1a0))
* **deps:** update dependency vitest to v5.1.2 ([#488](https://github.com/nonchan7720/manifold/issues/488)) ([6c8711a](https://github.com/nonchan7720/manifold/commit/6c8711a9c43163fa8146cbf5e129ce5b11c4106e))
* **deps:** update grafana/otel-lgtm docker tag to v0.41.2 ([#494](https://github.com/nonchan7720/manifold/issues/494)) ([4670403](https://github.com/nonchan7720/manifold/commit/46704031d128d69d2c551d7c692c739dc60bea8c))
* **deps:** update jdx/mise-action action to v5.4.0 ([#497](https://github.com/nonchan7720/manifold/issues/497)) ([3ff837d](https://github.com/nonchan7720/manifold/commit/3ff837db21abc67b4c4b3ed4329e4f8f97d19650))

## [1.27.2](https://github.com/nonchan7720/manifold/compare/v1.27.1...v1.27.2) (2026-11-30)


### Bug Fixes

* **deps:** update go patch dependencies ([#462](https://github.com/nonchan7720/manifold/issues/462)) ([21e245e](https://github.com/nonchan7720/manifold/commit/21e245e0b43bfa033890c97865f2370d6a03631a))
* **deps:** update go patch dependencies ([#466](https://github.com/nonchan7720/manifold/issues/466)) ([4be6b9e](https://github.com/nonchan7720/manifold/commit/4be6b9ee54cbc846257f463474a0123c0765d512))
* **deps:** update module github.com/aws/aws-sdk-go-v2/service/bedrockruntime to v1.64.0 ([#471](https://github.com/nonchan7720/manifold/issues/471)) ([31844fd](https://github.com/nonchan7720/manifold/commit/31844fd9b54e783089dbbedc7e5fc5359fa0694b))
* **deps:** update module github.com/micahparks/jwkset to v0.12.0 ([#414](https://github.com/nonchan7720/manifold/issues/414)) ([ae6aea4](https://github.com/nonchan7720/manifold/commit/ae6aea46e4c59d45d119049dcdfca3905b07860f))
* **deps:** update module modernc.org/sqlite to v1.63.0 ([#477](https://github.com/nonchan7720/manifold/issues/477)) ([17c2e74](https://github.com/nonchan7720/manifold/commit/17c2e742b61f66a630edaab46eda65cfc743649b))


### Miscellaneous

* **deps:** update actions/create-github-app-token action to v3.4.0 ([#463](https://github.com/nonchan7720/manifold/issues/463)) ([da5f0b5](https://github.com/nonchan7720/manifold/commit/da5f0b51d1e0875b6b420979e28f147af93d59d6))
* **deps:** update amannn/action-semantic-pull-request action to v6.1.3 ([#470](https://github.com/nonchan7720/manifold/issues/470)) ([b4f3990](https://github.com/nonchan7720/manifold/commit/b4f3990ef3740311c26230f8098c59acbf949fcd))
* **deps:** update dependency jose to v6.2.18 ([#459](https://github.com/nonchan7720/manifold/issues/459)) ([7e1acdc](https://github.com/nonchan7720/manifold/commit/7e1acdcd925d8116383310527a12ce4ae3cec7d4))
* **deps:** update grafana/otel-lgtm docker tag to v0.41.1 ([#468](https://github.com/nonchan7720/manifold/issues/468)) ([e653942](https://github.com/nonchan7720/manifold/commit/e653942aba9890e0a6f31971bc222f05f76175d9))
* **deps:** update jdx/mise-action action to v5.2.10 ([#460](https://github.com/nonchan7720/manifold/issues/460)) ([ac92d5f](https://github.com/nonchan7720/manifold/commit/ac92d5fc53f6d91579183e9a27b15e5264ce6122))
* **deps:** update jdx/mise-action action to v5.3.0 ([#472](https://github.com/nonchan7720/manifold/issues/472)) ([4a3f9cd](https://github.com/nonchan7720/manifold/commit/4a3f9cd48573f75b8021a5cf90d2e84715c9873f))
* **main:** release guardrails 1.26.3 ([#464](https://github.com/nonchan7720/manifold/issues/464)) ([4f58776](https://github.com/nonchan7720/manifold/commit/4f587762add273fda798c2a24d67f7ad46b196df))

## [1.27.1](https://github.com/nonchan7720/manifold/compare/v1.27.0...v1.27.1) (2026-11-25)


### Bug Fixes

* **deps:** update dependency playwright to v1.65.1 ([#445](https://github.com/nonchan7720/manifold/issues/445)) ([a0cd35d](https://github.com/nonchan7720/manifold/commit/a0cd35de5da875dfd4398a2a7d559dcf6ca41825))
* **deps:** update go minor dependencies と oasdiff v1.38+ への追従 ([#446](https://github.com/nonchan7720/manifold/issues/446)) ([6c2e9d1](https://github.com/nonchan7720/manifold/commit/6c2e9d17e84772de8dfa4c1c23c0792afd4ee5ce))
* **deps:** update go patch dependencies ([#452](https://github.com/nonchan7720/manifold/issues/452)) ([ff7dc29](https://github.com/nonchan7720/manifold/commit/ff7dc2970401c27a9e1bb65d184d1dfc4a912f50))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.5.9 ([#454](https://github.com/nonchan7720/manifold/issues/454)) ([0a93aa9](https://github.com/nonchan7720/manifold/commit/0a93aa96548c51ba03445468251853ef7493426e))
* **deps:** update module github.com/micahparks/keyfunc/v3 to v3.9.2 ([#442](https://github.com/nonchan7720/manifold/issues/442)) ([fad3174](https://github.com/nonchan7720/manifold/commit/fad317464a0dcc288c7b1ac28096b0a0645469b1))
* **deps:** update module golang.org/x/net to v0.63.0 ([#456](https://github.com/nonchan7720/manifold/issues/456)) ([8fb57dc](https://github.com/nonchan7720/manifold/commit/8fb57dc6375ee8f84c3a8802197cb97d75408399))
* **deps:** update module sigs.k8s.io/controller-runtime to v0.25.3 ([#451](https://github.com/nonchan7720/manifold/issues/451)) ([1ddb84e](https://github.com/nonchan7720/manifold/commit/1ddb84e6ed64cdcf9a68dce20d946db68f01ed5f))


### Miscellaneous

* **deps:** update actions/setup-go action to v7.1.0 ([#453](https://github.com/nonchan7720/manifold/issues/453)) ([45bd325](https://github.com/nonchan7720/manifold/commit/45bd32548c3f43e945fa4cff9183935177f8b5f4))
* **deps:** update aws-actions/amazon-ecr-login action to v2.2.0 ([#455](https://github.com/nonchan7720/manifold/issues/455)) ([09c3da3](https://github.com/nonchan7720/manifold/commit/09c3da33352002e954c7e4bc484f44185f9d7e87))
* **deps:** update dependency github:nonchan7720/depgraph to v0.1.12 ([#439](https://github.com/nonchan7720/manifold/issues/439)) ([3bac418](https://github.com/nonchan7720/manifold/commit/3bac4184f942497f63cdedd95af74c80e6f151cb))
* **deps:** update dependency github:nonchan7720/depgraph to v0.1.13 ([#440](https://github.com/nonchan7720/manifold/issues/440)) ([66719e6](https://github.com/nonchan7720/manifold/commit/66719e60fe86db61f6755b179e65d619f0fe25b3))
* **deps:** update dependency setup-envtest to v0.25.3 ([#450](https://github.com/nonchan7720/manifold/issues/450)) ([b0f0bc7](https://github.com/nonchan7720/manifold/commit/b0f0bc7abbdd943312d479b51941e81f8912ad55))
* **deps:** update dependency vite to v8.3.8 ([#436](https://github.com/nonchan7720/manifold/issues/436)) ([acf6d2e](https://github.com/nonchan7720/manifold/commit/acf6d2e6e4d7706ccfb622326cddc6dad39716b8))
* **deps:** update dependency vitest to v5.1.1 ([#458](https://github.com/nonchan7720/manifold/issues/458)) ([be37058](https://github.com/nonchan7720/manifold/commit/be37058bcdaa894db2e14fe73148eebea9872b49))
* **deps:** update grafana/otel-lgtm docker tag to v0.41.0 ([#443](https://github.com/nonchan7720/manifold/issues/443)) ([58b3a75](https://github.com/nonchan7720/manifold/commit/58b3a7569643836eec6d6d879297576b6aabe584))
* **deps:** update jdx/mise-action action to v5.2.8 ([#441](https://github.com/nonchan7720/manifold/issues/441)) ([59b3c4c](https://github.com/nonchan7720/manifold/commit/59b3c4c4ba862d692c49f98e59207bcfbfda41fa))
* **deps:** update jdx/mise-action action to v5.2.9 ([#448](https://github.com/nonchan7720/manifold/issues/448)) ([2cc73e2](https://github.com/nonchan7720/manifold/commit/2cc73e248664a5338d334c6653e59fcc1cd47eef))
* **deps:** update neo4j docker tag to v5.26.33 ([#438](https://github.com/nonchan7720/manifold/issues/438)) ([511889f](https://github.com/nonchan7720/manifold/commit/511889f12f7796bb2c4dc241195e97b8d3950fb8))
* **main:** release guardrails 1.26.2 ([#400](https://github.com/nonchan7720/manifold/issues/400)) ([ec7192c](https://github.com/nonchan7720/manifold/commit/ec7192c85ec85cb783b8dd45996a503b8eea8a30))

## [1.27.0](https://github.com/nonchan7720/manifold/compare/v1.26.2...v1.27.0) (2026-11-18)


### Features

* **guardrail:** ファイル用ガードレール manifold-guardrail file を追加 ([#391](https://github.com/nonchan7720/manifold/issues/391)) ([01c8a99](https://github.com/nonchan7720/manifold/commit/01c8a9983935474da80d19f09ac17bf26078fa9d))
* **guardrail:** 埋め込みリソースと resources/read、ファイルを検査対象に加える ([#381](https://github.com/nonchan7720/manifold/issues/381)) ([1fcb216](https://github.com/nonchan7720/manifold/commit/1fcb2167f042c076bbeb7b109c04e359538bd0f7))


### Bug Fixes

* **deps:** Go 1.27.4 へ更新し、guardrails の脆弱な依存（grpc / golang.org/x 系）を更新する ([#409](https://github.com/nonchan7720/manifold/issues/409)) ([eaecafa](https://github.com/nonchan7720/manifold/commit/eaecafa6fcfa9253ad844bb57ebd65e40fb1e62c))
* **deps:** update [@mcp-b](https://github.com/mcp-b) to v6.2.0 ([#434](https://github.com/nonchan7720/manifold/issues/434)) ([186f179](https://github.com/nonchan7720/manifold/commit/186f179f9fa92e94f35a63290ffe6fecdba73e59))
* **deps:** update dependency playwright to v1.65.0 ([#373](https://github.com/nonchan7720/manifold/issues/373)) ([43edf3e](https://github.com/nonchan7720/manifold/commit/43edf3ea9e8742a77db1f7a21343b8b77209abdd))
* **deps:** update go patch dependencies ([#393](https://github.com/nonchan7720/manifold/issues/393)) ([08c87d5](https://github.com/nonchan7720/manifold/commit/08c87d5c3400de579192ad899d07a0ec3d2d071c))
* **deps:** update go patch dependencies ([#405](https://github.com/nonchan7720/manifold/issues/405)) ([aebfb75](https://github.com/nonchan7720/manifold/commit/aebfb7565381a4c87976f361609ec3d192881276))
* **deps:** update go patch dependencies ([#413](https://github.com/nonchan7720/manifold/issues/413)) ([4a2e65d](https://github.com/nonchan7720/manifold/commit/4a2e65d3fa596177aa53d11f8e527567b86ae071))
* **deps:** update go patch dependencies ([#433](https://github.com/nonchan7720/manifold/issues/433)) ([b4f1ee2](https://github.com/nonchan7720/manifold/commit/b4f1ee262e13c46b2b7a8fad1e874d5e44efa6d4))
* **deps:** update go patch dependencies ([#435](https://github.com/nonchan7720/manifold/issues/435)) ([ea106f8](https://github.com/nonchan7720/manifold/commit/ea106f81bbb4f6f5118cb35a62390fc92c694617))
* **deps:** update module golang.org/x/oauth2 to v0.38.0 ([#415](https://github.com/nonchan7720/manifold/issues/415)) ([a9c7f2e](https://github.com/nonchan7720/manifold/commit/a9c7f2e3f90dee54626c85759654b6bcd0227123))


### Miscellaneous

* **deps:** lock file maintenance ([#428](https://github.com/nonchan7720/manifold/issues/428)) ([aead22e](https://github.com/nonchan7720/manifold/commit/aead22e9c7e8a7f43d31370035653e926ee18abf))
* **deps:** lock file maintenance ([#429](https://github.com/nonchan7720/manifold/issues/429)) ([193d89b](https://github.com/nonchan7720/manifold/commit/193d89b80acabe8158e7bdc61c1855e8af257ef6))
* **deps:** update amannn/action-semantic-pull-request action to v6.1.2 ([#404](https://github.com/nonchan7720/manifold/issues/404)) ([3f0fc67](https://github.com/nonchan7720/manifold/commit/3f0fc671e79d62efb5aff1a4a97e84c9b1e5a3c5))
* **deps:** update dependency jose to v6.2.16 ([#430](https://github.com/nonchan7720/manifold/issues/430)) ([be4c00d](https://github.com/nonchan7720/manifold/commit/be4c00dac3792e63579631b73c9785aaffc504b4))
* **deps:** update dependency jose to v6.2.17 ([#432](https://github.com/nonchan7720/manifold/issues/432)) ([dfc5287](https://github.com/nonchan7720/manifold/commit/dfc5287c669522c87cdb9de8707f35e06bafa671))
* **deps:** update dependency vite to v8.3.6 ([#401](https://github.com/nonchan7720/manifold/issues/401)) ([5a8f300](https://github.com/nonchan7720/manifold/commit/5a8f300238396a3bcafc1bb633144426e775c3d9))
* **deps:** update dependency vite to v8.3.7 ([#431](https://github.com/nonchan7720/manifold/issues/431)) ([181763c](https://github.com/nonchan7720/manifold/commit/181763c5c7c235aa630007adcecd665e7f78494a))
* **deps:** update docker/login-action action to v4.8.0 ([#406](https://github.com/nonchan7720/manifold/issues/406)) ([5a47ccf](https://github.com/nonchan7720/manifold/commit/5a47ccf51e079b07ed34e78738716a64fce0e5dc))
* **deps:** update grafana/otel-lgtm docker tag to v0.40.0 ([#412](https://github.com/nonchan7720/manifold/issues/412)) ([be8e880](https://github.com/nonchan7720/manifold/commit/be8e8803ac19a4065fb69386b0a0b72ba89d267a))
* **deps:** update jdx/mise-action action to v5.2.7 ([#411](https://github.com/nonchan7720/manifold/issues/411)) ([dfbcb0f](https://github.com/nonchan7720/manifold/commit/dfbcb0f1acda7776a2430ec2f66a5a598b234ee5))
* **deps:** update neo4j:5.26.32 docker digest to 42ef3eb ([#403](https://github.com/nonchan7720/manifold/issues/403)) ([d0e49c8](https://github.com/nonchan7720/manifold/commit/d0e49c88b69ec137068cbab7639ef0942ef527a9))

## [1.26.2](https://github.com/nonchan7720/manifold/compare/v1.26.1...v1.26.2) (2026-11-11)


### Miscellaneous

* release 1.26.2 ([19e3413](https://github.com/nonchan7720/manifold/commit/19e3413218c93c990e30d5bb02e12eb8ff9a38f5))

## [1.26.1](https://github.com/nonchan7720/manifold/compare/v1.26.0...v1.26.1) (2026-11-11)


### Bug Fixes

* **storage:** 保存するオブジェクトの ID に拡張子を付ける ([#379](https://github.com/nonchan7720/manifold/issues/379)) ([0560a8f](https://github.com/nonchan7720/manifold/commit/0560a8f38c158b5b8a5913c119812a2376efa4ff))

## [1.26.0](https://github.com/nonchan7720/manifold/compare/v1.25.1...v1.26.0) (2026-11-10)


### Features

* **cmd:** OpenAPI / Swagger ファイルの読み込みを検証する openapi dry-run を追加 ([#374](https://github.com/nonchan7720/manifold/issues/374)) ([f64874e](https://github.com/nonchan7720/manifold/commit/f64874eb36858f4704bbb4ec61ba2452e931d855))
* openapi generate で Swagger 2.x の spec から tools.file を生成できるようにする ([#375](https://github.com/nonchan7720/manifold/issues/375)) ([c28fb8c](https://github.com/nonchan7720/manifold/commit/c28fb8c9ac6181dcf04c1983d69a6fe0a8bc93ad))


### Bug Fixes

* **deps:** update go patch dependencies ([#365](https://github.com/nonchan7720/manifold/issues/365)) ([1e37a70](https://github.com/nonchan7720/manifold/commit/1e37a70d65426af4057748de1c3e8eda5d16c0ad))
* **deps:** update go patch dependencies to v0.37.2 ([#360](https://github.com/nonchan7720/manifold/issues/360)) ([efd3cc6](https://github.com/nonchan7720/manifold/commit/efd3cc60cb72fd30cde1e462dc0be984c1f1f30a))
* **deps:** update module github.com/go-ozzo/ozzo-validation/v4 to v4.5.0 ([#355](https://github.com/nonchan7720/manifold/issues/355)) ([6bd7fd8](https://github.com/nonchan7720/manifold/commit/6bd7fd8f71006f3c02a462ee070425f05eb10009))
* **deps:** update module github.com/micahparks/keyfunc/v3 to v3.9.1 ([#372](https://github.com/nonchan7720/manifold/issues/372)) ([b4c1298](https://github.com/nonchan7720/manifold/commit/b4c1298405d3ed34458657080c21e60341f2423b))
* **deps:** update module github.com/oasdiff/oasdiff to v1.35.0 ([#363](https://github.com/nonchan7720/manifold/issues/363)) ([d11e238](https://github.com/nonchan7720/manifold/commit/d11e238597b8d5290a401c9506226563f31233b9))
* **deps:** update module golang.org/x/sync to v0.25.0 ([#377](https://github.com/nonchan7720/manifold/issues/377)) ([ec821b0](https://github.com/nonchan7720/manifold/commit/ec821b06bc8bc3eb850ba7356ed120706424e019))
* **openapi:** [] を含む名前のサニタイズと GET/DELETE のボディ送信に対応し、Swagger を OpenAPI に揃える ([#378](https://github.com/nonchan7720/manifold/issues/378)) ([8471cf0](https://github.com/nonchan7720/manifold/commit/8471cf0fb4e1d3d8b19d45ee7db20fe121959d05))


### Miscellaneous

* **deps:** lock file maintenance ([#370](https://github.com/nonchan7720/manifold/issues/370)) ([be13a85](https://github.com/nonchan7720/manifold/commit/be13a85820a21d5ec48997158be681269ab5dd5b))
* **deps:** lock file maintenance ([#371](https://github.com/nonchan7720/manifold/issues/371)) ([f651227](https://github.com/nonchan7720/manifold/commit/f65122757819af9a1113a2d30d19f5fffb6a43a4))
* **deps:** update dependency @types/chrome to v0.3.7 ([#357](https://github.com/nonchan7720/manifold/issues/357)) ([1be7755](https://github.com/nonchan7720/manifold/commit/1be7755d67973e84558fa114dff9ce5964e0afb1))
* **deps:** update dependency vitest to v5.1.0 ([#376](https://github.com/nonchan7720/manifold/issues/376)) ([5a774dd](https://github.com/nonchan7720/manifold/commit/5a774dd4fa68f7c2c9001f06d309d109fdbeff71))
* **deps:** update gcr.io/distroless/static:nonroot docker digest to 25ac8f0 ([#364](https://github.com/nonchan7720/manifold/issues/364)) ([405e92f](https://github.com/nonchan7720/manifold/commit/405e92f021356a066916e48e6a02a1e41bff82ad))
* **deps:** update golang:1.27.3-bookworm docker digest to d9b6a1b ([#362](https://github.com/nonchan7720/manifold/issues/362)) ([39e840a](https://github.com/nonchan7720/manifold/commit/39e840afc7a9fffb822e798e00c1fefe9a6ec7ff))
* **deps:** update grafana/otel-lgtm docker tag to v0.39.0 ([#366](https://github.com/nonchan7720/manifold/issues/366)) ([55dd0bf](https://github.com/nonchan7720/manifold/commit/55dd0bf8beab5fe63756c520cfaba4ce4ce2ed08))
* **deps:** update jdx/mise-action action to v5.2.5 ([#368](https://github.com/nonchan7720/manifold/issues/368)) ([6807f6c](https://github.com/nonchan7720/manifold/commit/6807f6c15511442ef04abf08761ba9907de56213))
* **deps:** update jdx/mise-action action to v5.2.6 ([#369](https://github.com/nonchan7720/manifold/issues/369)) ([77e3766](https://github.com/nonchan7720/manifold/commit/77e37667876f24dca1293ff0b04a04b3beadb3f7))

## [1.25.1](https://github.com/nonchan7720/manifold/compare/v1.25.0...v1.25.1) (2026-11-04)


### Bug Fixes

* depgraph と modernize を導入し、検出された重複と不具合を直す ([#356](https://github.com/nonchan7720/manifold/issues/356)) ([db972c4](https://github.com/nonchan7720/manifold/commit/db972c455168068936d9acd734ef3f191364b907))
* **deps:** update go patch dependencies ([#358](https://github.com/nonchan7720/manifold/issues/358)) ([66233e4](https://github.com/nonchan7720/manifold/commit/66233e4b55acc05ade1d4764020260097506683b))

## [1.25.0](https://github.com/nonchan7720/manifold/compare/v1.24.1...v1.25.0) (2026-11-03)


### Features

* **auth:** 上流 MCP サーバー向け CIMD サポートを追加 ([#340](https://github.com/nonchan7720/manifold/issues/340)) ([2ace280](https://github.com/nonchan7720/manifold/commit/2ace280eff2e0dc6ed559cefc51ddd51a7610ba4))
* Google サービスアカウント認証と下流 JWT 検証を追加 ([#344](https://github.com/nonchan7720/manifold/issues/344)) ([fefb4bf](https://github.com/nonchan7720/manifold/commit/fefb4bfcd96b2e78a02acb7f401c6ad4306eaf99))
* **openapi:** tools.exclude に一致した operation をツール化しない ([#336](https://github.com/nonchan7720/manifold/issues/336)) ([78d27d2](https://github.com/nonchan7720/manifold/commit/78d27d2b02252d80a836f1588d3911b3e6fbac7b))


### Bug Fixes

* 1.25.0 リリース前レビューで見つかった不具合を修正する ([#349](https://github.com/nonchan7720/manifold/issues/349)) ([1e42dfc](https://github.com/nonchan7720/manifold/commit/1e42dfc7bfaefb9fd61e371b9e78b3108aa2295e))
* **auth:** DCR 登録を SSRF 対策済み httpClient 経由にし、secret 空の上流トークン交換を params 方式に固定する ([#348](https://github.com/nonchan7720/manifold/issues/348)) ([b127556](https://github.com/nonchan7720/manifold/commit/b1275562f11d726f104e2c94cdc959f0c9bbff18))
* **deps:** Go 1.27.3 へ更新し distroless digest を更新 / bump Go to 1.27.3 and distroless digest (eMudhra CA compromise) ([#332](https://github.com/nonchan7720/manifold/issues/332)) ([dd1741f](https://github.com/nonchan7720/manifold/commit/dd1741fb5772cc76b1c871d4305279971b93a24a))
* **deps:** update [@mcp-b](https://github.com/mcp-b) to v6 ([#198](https://github.com/nonchan7720/manifold/issues/198)) ([e4c0032](https://github.com/nonchan7720/manifold/commit/e4c0032861806f6837d0ec8d0097b1de5b940902))
* **deps:** update dependency playwright to v1.64.0 ([#310](https://github.com/nonchan7720/manifold/issues/310)) ([2487faa](https://github.com/nonchan7720/manifold/commit/2487faa1cab0649ac252a16cd17cb6f466e3f2f5))
* **deps:** update go minor dependencies ([#330](https://github.com/nonchan7720/manifold/issues/330)) ([70ef098](https://github.com/nonchan7720/manifold/commit/70ef0989ec02e79163e6547f9aea9f5d653efd2a))
* **deps:** update go patch dependencies ([#334](https://github.com/nonchan7720/manifold/issues/334)) ([60d7108](https://github.com/nonchan7720/manifold/commit/60d710895fe588ffed4a5a2491683f75b5b14212))
* **deps:** update go patch dependencies ([#346](https://github.com/nonchan7720/manifold/issues/346)) ([1403114](https://github.com/nonchan7720/manifold/commit/140311478ae89b73a6551c97a7373cbb4cf7c625))
* **deps:** update go patch dependencies ([#351](https://github.com/nonchan7720/manifold/issues/351)) ([0d49c1e](https://github.com/nonchan7720/manifold/commit/0d49c1e9070a76cc7544f485a0cc479daa566b21))
* **deps:** update js non-major dependencies ([#313](https://github.com/nonchan7720/manifold/issues/313)) ([47b7953](https://github.com/nonchan7720/manifold/commit/47b7953902ab9750a153ff1cec73768b4d0d87bc))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.5.0 ([#352](https://github.com/nonchan7720/manifold/issues/352)) ([524f434](https://github.com/nonchan7720/manifold/commit/524f4349e03d39ada86968a7e7663d99570fd3fb))
* **deps:** update module github.com/n-creativesystem/go-packages/lib/trace to v1.3.0 ([#309](https://github.com/nonchan7720/manifold/issues/309)) ([839c363](https://github.com/nonchan7720/manifold/commit/839c36387f2ca4ab2a47fbb7bdc6a93de590821f))
* **deps:** update module golang.org/x/net to v0.62.0 [security] ([#345](https://github.com/nonchan7720/manifold/issues/345)) ([7f2ecc6](https://github.com/nonchan7720/manifold/commit/7f2ecc615ccf0535bae3bdc10075a7abb239293e))
* **deps:** update webmcp-e2e scripts ([#331](https://github.com/nonchan7720/manifold/issues/331)) ([9522bae](https://github.com/nonchan7720/manifold/commit/9522bae58318106f1feb45459f130e8acb94755f))
* **edge:** タブの不正なツール定義でゲートウェイが落ちないようにする ([#325](https://github.com/nonchan7720/manifold/issues/325)) ([b4aaff4](https://github.com/nonchan7720/manifold/commit/b4aaff4afd09caeeef63575a5a4109c1106cb949))
* **oauth:** リフレッシュトークン・認可コードをログとスパンに出さない ([#327](https://github.com/nonchan7720/manifold/issues/327)) ([d850111](https://github.com/nonchan7720/manifold/commit/d850111f3214ce1bd28b0a940667886731395232))
* **ssrf:** 呼び出し側指定 URL の取得先検査を粒度を上げて常時有効にする ([#326](https://github.com/nonchan7720/manifold/issues/326)) ([c5f9d6a](https://github.com/nonchan7720/manifold/commit/c5f9d6a59ddbb3135938dd7aebc3651410d6a2d7))
* **storage:** ファイルの Content-Type 判定を mimetype に切り替える ([#341](https://github.com/nonchan7720/manifold/issues/341)) ([5b9705c](https://github.com/nonchan7720/manifold/commit/5b9705c15a2c0751e838fe13b861da2cb8f3e607))


### Miscellaneous

* **deps:** lock file maintenance ([#321](https://github.com/nonchan7720/manifold/issues/321)) ([0ad9281](https://github.com/nonchan7720/manifold/commit/0ad9281d4cef95106fa362101a0e36fa9a50ce67))
* **deps:** lock file maintenance ([#322](https://github.com/nonchan7720/manifold/issues/322)) ([da2a9b5](https://github.com/nonchan7720/manifold/commit/da2a9b56355ee1ed5fbe92e6d9afeda53b5a1d79))
* **deps:** update all github-actions minor update ([#338](https://github.com/nonchan7720/manifold/issues/338)) ([f49afd6](https://github.com/nonchan7720/manifold/commit/f49afd62ea30444cbb551bc9f47cf508183e9be8))
* **deps:** update dependency golangci-lint to v2.15.0 ([#335](https://github.com/nonchan7720/manifold/issues/335)) ([42be9bb](https://github.com/nonchan7720/manifold/commit/42be9bbd7f62ff855b4bc08c9b83622b279c6a9e))
* **deps:** update dependency vite to v8.2.4 [security] ([#329](https://github.com/nonchan7720/manifold/issues/329)) ([a04cbe3](https://github.com/nonchan7720/manifold/commit/a04cbe3a2d7d3499299bc4454f62d8e692454e20))
* **deps:** update dependency vitest to v5 ([#201](https://github.com/nonchan7720/manifold/issues/201)) ([7a66cbc](https://github.com/nonchan7720/manifold/commit/7a66cbc9e2350a5870ed0fae3837cba01f4adfcc))
* **deps:** update grafana/otel-lgtm docker tag to v0.38.0 ([#337](https://github.com/nonchan7720/manifold/issues/337)) ([c0ff65a](https://github.com/nonchan7720/manifold/commit/c0ff65a5015f0945ecef1217f15de18ae060b74a))
* **deps:** update grafana/otel-lgtm docker tag to v0.38.1 ([#350](https://github.com/nonchan7720/manifold/issues/350)) ([5237cf3](https://github.com/nonchan7720/manifold/commit/5237cf3005eaab839c3f191c30feac729ddfeb8d))
* **deps:** update jdx/mise-action action to v5.2.4 ([#354](https://github.com/nonchan7720/manifold/issues/354)) ([1be57f1](https://github.com/nonchan7720/manifold/commit/1be57f1f9cb114ec70a0090d4e048690ce6cfd0e))
* **deps:** update js non-major dependencies ([#333](https://github.com/nonchan7720/manifold/issues/333)) ([0d9616c](https://github.com/nonchan7720/manifold/commit/0d9616c2fd7a50385b41934de1376e95eb204b89))
* **deps:** update vite ([#199](https://github.com/nonchan7720/manifold/issues/199)) ([98b5604](https://github.com/nonchan7720/manifold/commit/98b5604d0508e2ba220532d2ab4ea02c0a5b91bc))

## [1.24.1](https://github.com/nonchan7720/manifold/compare/v1.24.0...v1.24.1) (2026-10-18)


### Bug Fixes

* **log:** OAuth の認可コード・state 等をアクセスログに出さない ([#320](https://github.com/nonchan7720/manifold/issues/320)) ([59de499](https://github.com/nonchan7720/manifold/commit/59de49933f153fbff3f14ce8ad715d7404160add))

## [1.24.0](https://github.com/nonchan7720/manifold/compare/v1.23.3...v1.24.0) (2026-10-17)


### Features

* **redis:** add redis.key_prefix to namespace all keys ([#318](https://github.com/nonchan7720/manifold/issues/318)) ([4e18dec](https://github.com/nonchan7720/manifold/commit/4e18dec78abfa480b1ef1eb864c323407d724ba3))

## [1.23.3](https://github.com/nonchan7720/manifold/compare/v1.23.2...v1.23.3) (2026-10-17)


### Bug Fixes

* OAuth2 自動検出の resource 検証を RFC 9728 §3.3 に準拠させる ([#315](https://github.com/nonchan7720/manifold/issues/315)) ([e8f5239](https://github.com/nonchan7720/manifold/commit/e8f52397cb85602ae2219ffa9df07b19d558733b))

## [1.23.2](https://github.com/nonchan7720/manifold/compare/v1.23.1...v1.23.2) (2026-10-16)


### Performance Improvements

* harden gateway for high concurrency and multi-replica Kubernetes deployments ([#311](https://github.com/nonchan7720/manifold/issues/311)) ([2ec226a](https://github.com/nonchan7720/manifold/commit/2ec226a54e9f606546b619e92b61843e3bb02548))

## [1.23.1](https://github.com/nonchan7720/manifold/compare/v1.23.0...v1.23.1) (2026-10-14)


### Bug Fixes

* **deps:** update dependency @modelcontextprotocol/sdk to v1.32.1 ([#300](https://github.com/nonchan7720/manifold/issues/300)) ([2936ea9](https://github.com/nonchan7720/manifold/commit/2936ea931ac18dccefb228cf2278999adf56db61))
* image/svg+xml 応答を画像として扱う ([#304](https://github.com/nonchan7720/manifold/issues/304)) ([a9709a9](https://github.com/nonchan7720/manifold/commit/a9709a9a4d7aaf997a59f25936ff41d47079a068))


### Miscellaneous

* **deps:** update all github-actions minor update ([#307](https://github.com/nonchan7720/manifold/issues/307)) ([69a7c29](https://github.com/nonchan7720/manifold/commit/69a7c291ea5e03a56305266250e4fb42663ae1d2))
* **deps:** update dependency jsdom to v30.1.2 ([#287](https://github.com/nonchan7720/manifold/issues/287)) ([83bf387](https://github.com/nonchan7720/manifold/commit/83bf387d24b3f47577722ac1ddb5d49d91caa7d6))
* **deps:** update grafana/otel-lgtm docker tag to v0.36.0 ([#308](https://github.com/nonchan7720/manifold/issues/308)) ([56e0703](https://github.com/nonchan7720/manifold/commit/56e0703a58a5ed1df1fe3ade28b32ec4fa2a0ebb))
* **deps:** update jdx/mise-action action to v5.1.2 ([#306](https://github.com/nonchan7720/manifold/issues/306)) ([d21f0ff](https://github.com/nonchan7720/manifold/commit/d21f0ffbbc55644f7241e660554af0ad4b6fa3ea))

## [1.23.0](https://github.com/nonchan7720/manifold/compare/v1.22.0...v1.23.0) (2026-10-12)


### Features

* **mcpsrv:** OpenAPI ツールに tool annotations を付与し x-mcp.annotations で上書き可能にする ([#301](https://github.com/nonchan7720/manifold/issues/301)) ([91beabe](https://github.com/nonchan7720/manifold/commit/91beabe05368de82a425a6c633f4951148d63745))

## [1.22.0](https://github.com/nonchan7720/manifold/compare/v1.21.0...v1.22.0) (2026-10-12)


### Features

* add a tools/call guardrail with a Bedrock Guardrails sidecar ([#299](https://github.com/nonchan7720/manifold/issues/299)) ([9572608](https://github.com/nonchan7720/manifold/commit/9572608c5b4f8330ae5c166303f64f587708e635))


### Bug Fixes

* **audit:** redact secrets from recorded arguments and errors ([#297](https://github.com/nonchan7720/manifold/issues/297)) ([096c313](https://github.com/nonchan7720/manifold/commit/096c313a8ad9a340a1bd51e668f476debc349482))

## [1.21.0](https://github.com/nonchan7720/manifold/compare/v1.20.2...v1.21.0) (2026-10-12)


### Features

* support MCP prompts for MCP and OpenAPI backends ([#294](https://github.com/nonchan7720/manifold/issues/294)) ([6ccb28a](https://github.com/nonchan7720/manifold/commit/6ccb28a0692599e740c1efb4538d77d9149c8937))

## [1.20.2](https://github.com/nonchan7720/manifold/compare/v1.20.1...v1.20.2) (2026-10-12)


### Bug Fixes

* **deps:** update go patch dependencies ([#291](https://github.com/nonchan7720/manifold/issues/291)) ([978146d](https://github.com/nonchan7720/manifold/commit/978146decd5202c7278b6068882126eac75b365a))
* **deps:** update go-redis to v9.23.0 ([#280](https://github.com/nonchan7720/manifold/issues/280)) ([ce2a95b](https://github.com/nonchan7720/manifold/commit/ce2a95bc9467939648bfefc601dd43b12aeeb0c4))
* **deps:** update module github.com/alicebob/miniredis/v2 to v2.40.0 ([#292](https://github.com/nonchan7720/manifold/issues/292)) ([9833fb9](https://github.com/nonchan7720/manifold/commit/9833fb95b024efcd806af6a1d4869320b4ada346))
* **deps:** update module golang.org/x/net to v0.61.0 ([#293](https://github.com/nonchan7720/manifold/issues/293)) ([9ca49f2](https://github.com/nonchan7720/manifold/commit/9ca49f285500f931fd12727bce44b75aaba7cce0))
* **deps:** update opentelemetry ([#281](https://github.com/nonchan7720/manifold/issues/281)) ([d8e972f](https://github.com/nonchan7720/manifold/commit/d8e972fc28a2a6c6a34fd412b57123a5f3fa9177))


### Miscellaneous

* **deps:** lock file maintenance ([#289](https://github.com/nonchan7720/manifold/issues/289)) ([d230742](https://github.com/nonchan7720/manifold/commit/d230742c8c10e1a4b5a21a2e0b0c3e04a8c4b44e))
* **deps:** update golang version to v1.27.2 ([#290](https://github.com/nonchan7720/manifold/issues/290)) ([82c9239](https://github.com/nonchan7720/manifold/commit/82c923930d33bdba7b366ed2905792defe22ca93))
* **deps:** update jdx/mise-action action to v5.1.0 ([#285](https://github.com/nonchan7720/manifold/issues/285)) ([7e6616f](https://github.com/nonchan7720/manifold/commit/7e6616f595d2a44a02f65f332be000a3e9f4dbd4))
* **deps:** update jdx/mise-action action to v5.1.1 ([#288](https://github.com/nonchan7720/manifold/issues/288)) ([6645a32](https://github.com/nonchan7720/manifold/commit/6645a32ace776e5acfa4fbd75df98edb71f51cf2))

## [1.20.1](https://github.com/nonchan7720/manifold/compare/v1.20.0...v1.20.1) (2026-10-10)


### Bug Fixes

* add resultType to relayed tools/call and resources/read results ([#283](https://github.com/nonchan7720/manifold/issues/283)) ([1f15aac](https://github.com/nonchan7720/manifold/commit/1f15aac457fd8a502ae4e2994e62a66017814871))
* **deps:** update dependency @modelcontextprotocol/sdk to v1.32.0 ([#260](https://github.com/nonchan7720/manifold/issues/260)) ([24e0132](https://github.com/nonchan7720/manifold/commit/24e01328fb97e756f8252bc3ddbd52062cfe6f1d))

## [1.20.0](https://github.com/nonchan7720/manifold/compare/v1.18.0...v1.20.0) (2026-10-09)


### Features

* convert format: binary fields in JSON responses to media URLs and resolve them in Swagger 2 JSON requests ([#247](https://github.com/nonchan7720/manifold/issues/247)) ([e0c0637](https://github.com/nonchan7720/manifold/commit/e0c06371d0ea36e78ac91c7ac600cbbc7d00b17e))
* support MCP Apps on MCP backends ([#265](https://github.com/nonchan7720/manifold/issues/265)) ([69508a5](https://github.com/nonchan7720/manifold/commit/69508a5feb1fa4d97057e0474a5a03013b08678d))
* tool filtering/renaming, result cache and audit log ([#231](https://github.com/nonchan7720/manifold/issues/231)) ([2c710cf](https://github.com/nonchan7720/manifold/commit/2c710cf82f15851f347b10a39877297c4b8fd93c))
* **toolsearch:** port tool_search from [#52](https://github.com/nonchan7720/manifold/issues/52) as a policy-aware middleware ([#232](https://github.com/nonchan7720/manifold/issues/232)) ([103a310](https://github.com/nonchan7720/manifold/commit/103a31016e778f734998c91d8579e9eedb6f285f))


### Bug Fixes

* address 1.19.0 release review follow-ups ([#239](https://github.com/nonchan7720/manifold/issues/239)) ([#242](https://github.com/nonchan7720/manifold/issues/242)) ([d47d55c](https://github.com/nonchan7720/manifold/commit/d47d55cd26659c5982ed003219ef3d7751817897))
* **cache:** key tool cache by identityKey too and add gateway.toolSearch.enabled ([#236](https://github.com/nonchan7720/manifold/issues/236)) ([bf665ad](https://github.com/nonchan7720/manifold/commit/bf665add76dc698814094b5147b1bdfbfecef114))
* **deps:** update dependency @modelcontextprotocol/sdk to v1.31.0 [security] ([#263](https://github.com/nonchan7720/manifold/issues/263)) ([9c12bf3](https://github.com/nonchan7720/manifold/commit/9c12bf3af3622400317dd2d688b1aaec852cd40f))
* **deps:** update go minor dependencies ([#261](https://github.com/nonchan7720/manifold/issues/261)) ([980e3cb](https://github.com/nonchan7720/manifold/commit/980e3cb0758a9d1fa8e590e2ee59395891f69e89))
* **deps:** update go minor dependencies ([#279](https://github.com/nonchan7720/manifold/issues/279)) ([81b33de](https://github.com/nonchan7720/manifold/commit/81b33de39891942fd564c2a88ce93ce5b032bd2b))
* **deps:** update go patch dependencies ([#278](https://github.com/nonchan7720/manifold/issues/278)) ([56523e4](https://github.com/nonchan7720/manifold/commit/56523e40a182bce8fda56ca63081a2edc0e53587))
* **deps:** update go patch dependencies to v0.37.1 ([#228](https://github.com/nonchan7720/manifold/issues/228)) ([2cee614](https://github.com/nonchan7720/manifold/commit/2cee614ebf251999f3b8df9b47862df9e5d6f972))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.4.11 ([#259](https://github.com/nonchan7720/manifold/issues/259)) ([4f4f36a](https://github.com/nonchan7720/manifold/commit/4f4f36a0e977f58c57a0003c8271588723f56fb3))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.4.12 ([#268](https://github.com/nonchan7720/manifold/issues/268)) ([7a71ef3](https://github.com/nonchan7720/manifold/commit/7a71ef3e806b7390cd8c91e574f76c2c47275f0e))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.4.13 ([#273](https://github.com/nonchan7720/manifold/issues/273)) ([42f1a42](https://github.com/nonchan7720/manifold/commit/42f1a42208c164f6c4b2a5517863df4f735c756d))
* **deps:** update module github.com/oasdiff/oasdiff to v1.33.0 ([#272](https://github.com/nonchan7720/manifold/issues/272)) ([747f3f1](https://github.com/nonchan7720/manifold/commit/747f3f19cb42c36362d2b21b16e031155ea0d526))
* **deps:** update module github.com/sahilm/fuzzy to v0.1.3 ([#234](https://github.com/nonchan7720/manifold/issues/234)) ([8d1fa19](https://github.com/nonchan7720/manifold/commit/8d1fa19074304a7340df34e35e08e9c75fe09c06))
* **deps:** update module golang.org/x/net to v0.60.0 [security] ([#274](https://github.com/nonchan7720/manifold/issues/274)) ([bde4f13](https://github.com/nonchan7720/manifold/commit/bde4f13afc5d779c6d4edebc9bd375c76ae307aa))
* **deps:** update module golang.org/x/sync to v0.24.0 ([#276](https://github.com/nonchan7720/manifold/issues/276)) ([133ae97](https://github.com/nonchan7720/manifold/commit/133ae976bbb986eb2ebcf86e1059850b890a36d1))
* **deps:** update module sigs.k8s.io/controller-runtime to v0.25.2 ([#271](https://github.com/nonchan7720/manifold/issues/271)) ([b990205](https://github.com/nonchan7720/manifold/commit/b9902056eff05a405d2eb58b2374f7c388b7934c))
* **deps:** update opentelemetry ([#275](https://github.com/nonchan7720/manifold/issues/275)) ([43dd5ef](https://github.com/nonchan7720/manifold/commit/43dd5ef888d044560c801e50f827872950c3b768))
* detect an explicit empty baseURL under env expansion and keep create_pairing_code out of tools filters ([#244](https://github.com/nonchan7720/manifold/issues/244)) ([792d89b](https://github.com/nonchan7720/manifold/commit/792d89b7469721fdeb432c26cccc766bd18a270a))
* drop stale tool cache on tool replacement and refuse an unresolvable baseURL ([#238](https://github.com/nonchan7720/manifold/issues/238)) ([04ebf63](https://github.com/nonchan7720/manifold/commit/04ebf63826d5b44e0cf8c6fbd7092c3cd2256c37))
* keep a new-protocol host's protocol version from reaching MCP backends ([#266](https://github.com/nonchan7720/manifold/issues/266)) ([b520cc0](https://github.com/nonchan7720/manifold/commit/b520cc09fe5647a40f35d289268f21e20faf3a6c))
* **openapi:** base64-encode binary responses only for successful non-text responses ([#251](https://github.com/nonchan7720/manifold/issues/251)) ([36cae37](https://github.com/nonchan7720/manifold/commit/36cae374a4a7efdda3d3f496ded892ca88184cf9))


### Miscellaneous

* **deps:** lock file maintenance ([#240](https://github.com/nonchan7720/manifold/issues/240)) ([445c68b](https://github.com/nonchan7720/manifold/commit/445c68b9f34548a2df3a45556be2b8c9d456331a))
* **deps:** lock file maintenance ([#241](https://github.com/nonchan7720/manifold/issues/241)) ([d3f8be8](https://github.com/nonchan7720/manifold/commit/d3f8be8baef19dc9ff7766aefcbe27d2bfecf3c2))
* **deps:** update dependency @types/chrome to v0.3.4 ([#258](https://github.com/nonchan7720/manifold/issues/258)) ([0882718](https://github.com/nonchan7720/manifold/commit/0882718925d69f508de5808fe4a50f9af9995385))
* **deps:** update dependency golangci-lint to v2.14.0 ([#230](https://github.com/nonchan7720/manifold/issues/230)) ([938a1c9](https://github.com/nonchan7720/manifold/commit/938a1c974c512c1426a8f5945dbfd8dffa33b5ca))
* **deps:** update dependency jsdom to v30.1.1 ([#224](https://github.com/nonchan7720/manifold/issues/224)) ([b96b92a](https://github.com/nonchan7720/manifold/commit/b96b92aa4d3d01aa2a7690a772afba34a823a205))
* **deps:** update dependency setup-envtest to v0.25.2 ([#270](https://github.com/nonchan7720/manifold/issues/270)) ([b574219](https://github.com/nonchan7720/manifold/commit/b5742194663ee2f8a592f281302c522d8b2192b6))
* **deps:** update docker/dockerfile:1 docker digest to 4edf897 ([#267](https://github.com/nonchan7720/manifold/issues/267)) ([e2f9038](https://github.com/nonchan7720/manifold/commit/e2f9038d2371ed729926b5ca0999b8a9d9cb86b8))
* **deps:** update grafana/otel-lgtm docker tag to v0.35.0 ([#101](https://github.com/nonchan7720/manifold/issues/101)) ([e98ba53](https://github.com/nonchan7720/manifold/commit/e98ba53fb70bcee914346c28097572ff2545b029))
* **deps:** update jdx/mise-action action to v5 ([#262](https://github.com/nonchan7720/manifold/issues/262)) ([7e603ff](https://github.com/nonchan7720/manifold/commit/7e603ffa984c3ad0e7aa5a6c733c81ca277a2f4d))
* **deps:** update jdx/mise-action action to v5.0.1 ([#269](https://github.com/nonchan7720/manifold/issues/269)) ([dfe9298](https://github.com/nonchan7720/manifold/commit/dfe929894403be6c665bd8f0b4123c93a867eb3b))
* release 1.20.0 ([#253](https://github.com/nonchan7720/manifold/issues/253)) ([f8a5bb6](https://github.com/nonchan7720/manifold/commit/f8a5bb627d33496f2d6264fe14e95c7856dceefd))
* release 1.20.0 ([#256](https://github.com/nonchan7720/manifold/issues/256)) ([2689004](https://github.com/nonchan7720/manifold/commit/26890046488f18c4256a532dd249473feec9c9f8))


### Documentation

* update README for binary JSON fields and render the architecture diagram with Mermaid ([#257](https://github.com/nonchan7720/manifold/issues/257)) ([ca7edaf](https://github.com/nonchan7720/manifold/commit/ca7edaf7f5eaab97f25539c455c464dbe7b2d909))

## [1.18.0](https://github.com/nonchan7720/manifold/compare/v1.17.0...v1.18.0) (2026-09-30)


### Features

* **a2a:** expose A2A agents as MCP servers via the agents directive ([#210](https://github.com/nonchan7720/manifold/issues/210)) ([16ac430](https://github.com/nonchan7720/manifold/commit/16ac4308e8df8b7557c297822340106a5e46b08a))
* **config:** attach A2A agents to mcpServers entries and add skills filter ([#223](https://github.com/nonchan7720/manifold/issues/223)) ([9d67a35](https://github.com/nonchan7720/manifold/commit/9d67a35b88e1fbdcc53632cf6b487c2d3b33e948))
* **config:** group mcpServers and agents into services for tool authorization ([#225](https://github.com/nonchan7720/manifold/issues/225)) ([169254c](https://github.com/nonchan7720/manifold/commit/169254c86ac4b2751e1aff09af3981c96d92e1d7))
* **mcp-list:** return OpenAPI summary and description per tool in /mcp/list?tools=true ([#220](https://github.com/nonchan7720/manifold/issues/220)) ([b8ca29e](https://github.com/nonchan7720/manifold/commit/b8ca29ef19085e644fea0fd9bc749aec3f512258))


### Bug Fixes

* **a2a:** tools/list shows no skills in strict MCP clients (cacheScope) and v0.3 cards without preferredTransport ([#213](https://github.com/nonchan7720/manifold/issues/213)) ([a43249f](https://github.com/nonchan7720/manifold/commit/a43249f895844e3baa7c2e158f13e4b3b402c8a9))
* **config:** skip directories when expanding include globs ([#217](https://github.com/nonchan7720/manifold/issues/217)) ([3b8eb36](https://github.com/nonchan7720/manifold/commit/3b8eb361318f2a05e34706f182d8d7ffbfd953e0))


### Miscellaneous

* **deps:** drop the direct dependency on a2a-go v0.3 ([#221](https://github.com/nonchan7720/manifold/issues/221)) ([ef214f7](https://github.com/nonchan7720/manifold/commit/ef214f7e29a7fd0d687b12c01ff4875f955508ab))
* **release:** point the main manifest at the last release made on main ([#222](https://github.com/nonchan7720/manifold/issues/222)) ([0ec7a51](https://github.com/nonchan7720/manifold/commit/0ec7a51406e227cf466bde9bc0c13b12bcb7f432))

## [1.17.1](https://github.com/nonchan7720/manifold/compare/v1.17.0...v1.17.1) (2026-09-28)


### Bug Fixes

* **config:** skip directories when expanding include globs ([#214](https://github.com/nonchan7720/manifold/issues/214)) ([b1e2100](https://github.com/nonchan7720/manifold/commit/b1e21000979fb3bde511991043cf26f64f6a5d40))

## [1.17.0](https://github.com/nonchan7720/manifold/compare/v1.16.0...v1.17.0) (2026-09-28)


### Features

* **config:** support top-level include directive to split mcpServers into separate files ([#205](https://github.com/nonchan7720/manifold/issues/205)) ([2d59189](https://github.com/nonchan7720/manifold/commit/2d591897caf918c5dc13081bd78f07e7314f1e63))


### Miscellaneous

* add SessionStart hook to install mise tools in Claude Code on the web ([#206](https://github.com/nonchan7720/manifold/issues/206)) ([e176584](https://github.com/nonchan7720/manifold/commit/e176584e01e457dd5606614431d59059879351d9))
* **deps:** lock file maintenance ([#208](https://github.com/nonchan7720/manifold/issues/208)) ([f6e4f77](https://github.com/nonchan7720/manifold/commit/f6e4f7702c2b0b8dee94e8209f134e8323b46ca6))
* **deps:** lock file maintenance ([#209](https://github.com/nonchan7720/manifold/issues/209)) ([fc818ce](https://github.com/nonchan7720/manifold/commit/fc818ce10c1b4e6e32ec3420ec0e10e34345f9b2))

## [1.16.0](https://github.com/nonchan7720/manifold/compare/v1.15.1...v1.16.0) (2026-09-27)


### Features

* **openapi:** add breaking-change detection with oasdiff ([#202](https://github.com/nonchan7720/manifold/issues/202)) ([207d61c](https://github.com/nonchan7720/manifold/commit/207d61cb610d4fa78002f251d134c4186dea64a5))
* **openapi:** detect breaking changes on spec refresh and add per-tool impact view ([#204](https://github.com/nonchan7720/manifold/issues/204)) ([885a618](https://github.com/nonchan7720/manifold/commit/885a6186b3b9a9ee54068cf71ba3e09c83656f9b))

## [1.15.1](https://github.com/nonchan7720/manifold/compare/v1.15.0...v1.15.1) (2026-09-25)


### Bug Fixes

* **deps:** update dependency @modelcontextprotocol/sdk to v1.30.1 ([#196](https://github.com/nonchan7720/manifold/issues/196)) ([20569dd](https://github.com/nonchan7720/manifold/commit/20569dd3262e94addb8eda64b71754c97b2f5e7f))
* **deps:** update go minor dependencies ([#197](https://github.com/nonchan7720/manifold/issues/197)) ([9c4deb3](https://github.com/nonchan7720/manifold/commit/9c4deb30dbabcc6170082aac55df23b4114ded52))
* **deps:** update go patch dependencies ([#189](https://github.com/nonchan7720/manifold/issues/189)) ([7bc5560](https://github.com/nonchan7720/manifold/commit/7bc5560a49ac8b468bb05a249415b4b27079c671))
* **deps:** update go patch dependencies ([#195](https://github.com/nonchan7720/manifold/issues/195)) ([aa0ff96](https://github.com/nonchan7720/manifold/commit/aa0ff96592d78e5acd937e64ea71996c08e7a505))
* **deps:** update webmcp-e2e scripts ([#192](https://github.com/nonchan7720/manifold/issues/192)) ([a134fda](https://github.com/nonchan7720/manifold/commit/a134fda2e65c4e73d7205289e9752d92a6b7765a))


### Miscellaneous

* **deps:** update all github-actions minor update ([#193](https://github.com/nonchan7720/manifold/issues/193)) ([4ff0e32](https://github.com/nonchan7720/manifold/commit/4ff0e32e6f067e1165507872bea053f3cdfe9722))
* **deps:** update gcr.io/distroless/static:nonroot docker digest to e2e927e ([#194](https://github.com/nonchan7720/manifold/issues/194)) ([ab56175](https://github.com/nonchan7720/manifold/commit/ab561757ae7376f78229b6c9aae22a03b5bc40f7))
* **deps:** update golang version to v1.27.1 ([#176](https://github.com/nonchan7720/manifold/issues/176)) ([193949f](https://github.com/nonchan7720/manifold/commit/193949f0da57ee3523f54e4d4c32443bc81fc6e2))
* **deps:** update js non-major dependencies ([#200](https://github.com/nonchan7720/manifold/issues/200)) ([7ca2680](https://github.com/nonchan7720/manifold/commit/7ca2680c6d0dc61e7c196f9b5ad94fbea7a2f4d5))
* **renovate:** group JS package updates ([#191](https://github.com/nonchan7720/manifold/issues/191)) ([45350fa](https://github.com/nonchan7720/manifold/commit/45350fab7af23c12401bb38aa6fe4f4359cef6ad))

## [1.15.0](https://github.com/nonchan7720/manifold/compare/v1.14.0...v1.15.0) (2026-09-21)


### Features

* **auth:** OAuth Client ID Metadata Document (CIMD) に対応する ([#165](https://github.com/nonchan7720/manifold/issues/165)) ([d6ba89c](https://github.com/nonchan7720/manifold/commit/d6ba89cb6b88f7150a9dd15625f0bb8b034d18b8))
* **openapi:** load OpenAPI spec from Kubernetes ConfigMap ([#187](https://github.com/nonchan7720/manifold/issues/187)) ([1c548cb](https://github.com/nonchan7720/manifold/commit/1c548cb5763cbbb23ff53acd6ea9bb1ddf668895))
* **openapi:** tools.file 設定時は spec を任意にする ([#169](https://github.com/nonchan7720/manifold/issues/169)) ([ba7928c](https://github.com/nonchan7720/manifold/commit/ba7928ccc80e6abffd1dc76bde59220a7a091413))


### Bug Fixes

* **auth:** DCR クライアントを登録元 MCP サーバーに束縛する ([#168](https://github.com/nonchan7720/manifold/issues/168)) ([740c1f7](https://github.com/nonchan7720/manifold/commit/740c1f78eed042788f395556c8613d354e8a1a52))
* **deps:** update go minor dependencies ([#177](https://github.com/nonchan7720/manifold/issues/177)) ([e1828b3](https://github.com/nonchan7720/manifold/commit/e1828b37592bfb5b03dbeeac79fea7a130f8d608))
* **deps:** update go patch dependencies ([#171](https://github.com/nonchan7720/manifold/issues/171)) ([29eaeeb](https://github.com/nonchan7720/manifold/commit/29eaeebe9f4bb19d209be3cfccfa331a71832215))
* **deps:** update go patch dependencies ([#180](https://github.com/nonchan7720/manifold/issues/180)) ([51b120b](https://github.com/nonchan7720/manifold/commit/51b120b829a53a7a77cc6c35db6b5a8debe8a560))
* **deps:** update go patch dependencies ([#185](https://github.com/nonchan7720/manifold/issues/185)) ([dab3f28](https://github.com/nonchan7720/manifold/commit/dab3f28763e8304f77d63f777db461e9883e7d21))
* **deps:** update go patch dependencies ([#186](https://github.com/nonchan7720/manifold/issues/186)) ([3f4cd7c](https://github.com/nonchan7720/manifold/commit/3f4cd7c61beda9269fc98d88b5be9137fdae4f65))
* **deps:** update golang.org/x ([#173](https://github.com/nonchan7720/manifold/issues/173)) ([939f03a](https://github.com/nonchan7720/manifold/commit/939f03a8fa1e5504838235876a58470b51aac523))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.4.4 ([#183](https://github.com/nonchan7720/manifold/issues/183)) ([62c1976](https://github.com/nonchan7720/manifold/commit/62c1976e00b49e5a9f9db1f6a62b7a028506dd75))
* **deps:** update module github.com/getkin/kin-openapi to v0.149.0 ([#163](https://github.com/nonchan7720/manifold/issues/163)) ([b45b520](https://github.com/nonchan7720/manifold/commit/b45b52042cbe656c9328adaf4e933202393a1d4d))
* **deps:** update module github.com/micahparks/keyfunc/v3 to v3.8.2 ([#181](https://github.com/nonchan7720/manifold/issues/181)) ([b6d1233](https://github.com/nonchan7720/manifold/commit/b6d1233dec038234082bb17c98e8e5e07746f460))
* **deps:** update module golang.org/x/net to v0.59.0 ([#184](https://github.com/nonchan7720/manifold/issues/184)) ([8687901](https://github.com/nonchan7720/manifold/commit/8687901d6d0e2cab21401740cbf57b975d70b0c1))
* **deps:** update module modernc.org/sqlite to v1.58.0 ([#174](https://github.com/nonchan7720/manifold/issues/174)) ([8c2e736](https://github.com/nonchan7720/manifold/commit/8c2e736e205ad11e084b681a658c0d6d8672e71b))


### Miscellaneous

* **deps:** update aws-actions/configure-aws-credentials action to v6.2.4 ([#170](https://github.com/nonchan7720/manifold/issues/170)) ([a4b2a01](https://github.com/nonchan7720/manifold/commit/a4b2a01ad5751a073d35b03a975f5757218f7c53))
* **deps:** update dependency golangci-lint to v2.13.2 ([#160](https://github.com/nonchan7720/manifold/issues/160)) ([4d1e2bd](https://github.com/nonchan7720/manifold/commit/4d1e2bd732bcf911ab57023149bf67918343b091))
* **deps:** update docker/setup-qemu-action action to v4.3.0 ([#172](https://github.com/nonchan7720/manifold/issues/172)) ([789ddbf](https://github.com/nonchan7720/manifold/commit/789ddbf1e528b23771396887d8a2bc1a014a7fe1))


### Documentation

* **examples:** show OPA authz on an MCP backend server and add an e2e test ([#178](https://github.com/nonchan7720/manifold/issues/178)) ([a555163](https://github.com/nonchan7720/manifold/commit/a555163fbf82413d85ff2d78500c4575cd7cd319))

## [1.14.0](https://github.com/nonchan7720/manifold/compare/v1.13.0...v1.14.0) (2026-09-04)


### Features

* **openapi:** `manifold openapi generate --check` で生成物の drift を検出する ([#162](https://github.com/nonchan7720/manifold/issues/162)) ([c5a191d](https://github.com/nonchan7720/manifold/commit/c5a191d6d57f7122a8f7c9da86ddd95e05205c8f))
* **openapi:** 生成される MCP ツールの表示と、生成物 YAML からの起動に対応する ([#161](https://github.com/nonchan7720/manifold/issues/161)) ([7ab5eaa](https://github.com/nonchan7720/manifold/commit/7ab5eaa9587eff8e2b83c45494b3b5e4bb1a94fc))

## [1.13.0](https://github.com/nonchan7720/manifold/compare/v1.12.0...v1.13.0) (2026-09-04)


### Features

* **telemetry:** OTLP エクスポーターに任意のヘッダーを設定できるようにする ([#153](https://github.com/nonchan7720/manifold/issues/153)) ([a82c163](https://github.com/nonchan7720/manifold/commit/a82c163bce4603a826d1fbe9c7ff664e3bd56835))


### Bug Fixes

* **deps:** update go minor dependencies ([#137](https://github.com/nonchan7720/manifold/issues/137)) ([8192a48](https://github.com/nonchan7720/manifold/commit/8192a48520d6452443484eb3f03df1c42dbbb187))
* **deps:** update go minor dependencies ([#159](https://github.com/nonchan7720/manifold/issues/159)) ([e845339](https://github.com/nonchan7720/manifold/commit/e845339b9f2b3eefc7e4dcdc54c94b81e67f632b))
* **deps:** update go patch dependencies ([#158](https://github.com/nonchan7720/manifold/issues/158)) ([30d9af8](https://github.com/nonchan7720/manifold/commit/30d9af820924de1b74a4b73956ce497c4de27feb))
* **deps:** update module golang.org/x/net to v0.58.0 ([#139](https://github.com/nonchan7720/manifold/issues/139)) ([120662c](https://github.com/nonchan7720/manifold/commit/120662c30295845f4ddb74d5a0828bfbe1606cde))
* **deps:** update opentelemetry ([#135](https://github.com/nonchan7720/manifold/issues/135)) ([6e193af](https://github.com/nonchan7720/manifold/commit/6e193af5620c2b9ca331f40be03b06b63deb79c3))
* **deps:** update opentelemetry ([#157](https://github.com/nonchan7720/manifold/issues/157)) ([dc67ffb](https://github.com/nonchan7720/manifold/commit/dc67ffbf1018d8e47d165e0bb86ed929b0873876))


### Miscellaneous

* **deps:** update golang to 1.27.0 (pin patch version, update go.mod) ([#156](https://github.com/nonchan7720/manifold/issues/156)) ([57917ed](https://github.com/nonchan7720/manifold/commit/57917edb8ee97265c79a80fe35752ba7381dc72c))

## [1.12.0](https://github.com/nonchan7720/manifold/compare/v1.11.0...v1.12.0) (2026-08-28)


### Features

* make OPA decision input configurable and move catalog authz to OPA ([#145](https://github.com/nonchan7720/manifold/issues/145)) ([0f9512e](https://github.com/nonchan7720/manifold/commit/0f9512e60f9045acae20dacded962c17f6c9031c))
* resolve OPA decision input fields from inbound headers ([#146](https://github.com/nonchan7720/manifold/issues/146)) ([11882bc](https://github.com/nonchan7720/manifold/commit/11882bc7783854ee8c9fa4136e791e7351409d41))

## [1.11.0](https://github.com/nonchan7720/manifold/compare/v1.10.1...v1.11.0) (2026-08-27)


### Features

* allow per-request authz bypass via header (phase 4) ([#142](https://github.com/nonchan7720/manifold/issues/142)) ([940c854](https://github.com/nonchan7720/manifold/commit/940c8549f8e4c0f54de665200b16d201e4d9ab9d))
* enforce OPA tool authorization on tools/list and tools/call (phase 2) ([#132](https://github.com/nonchan7720/manifold/issues/132)) ([82b6f00](https://github.com/nonchan7720/manifold/commit/82b6f00683ff30ec05b10bd1d2e0038275dab205))
* expose unfiltered tool catalog via /mcp/list?tools=true (phase 3) ([#140](https://github.com/nonchan7720/manifold/issues/140)) ([15cc47b](https://github.com/nonchan7720/manifold/commit/15cc47b07712ef527cb74234d8b18308fca7bdda))
* OPA sidecar tool authorization (PEP) ([#128](https://github.com/nonchan7720/manifold/issues/128)) ([6b75a6b](https://github.com/nonchan7720/manifold/commit/6b75a6bd06d929a5f0aed381a6b55a323bf76f03))


### Bug Fixes

* HTTPバックエンドのMCPセッションをリクエストごとに分離する ([#144](https://github.com/nonchan7720/manifold/issues/144)) ([aa8adda](https://github.com/nonchan7720/manifold/commit/aa8adda187e2956417cf8519197d0309c8caedff))


### Miscellaneous

* **deps:** update aws-actions/amazon-ecr-login action to v2.1.7 ([#141](https://github.com/nonchan7720/manifold/issues/141)) ([1ca0e76](https://github.com/nonchan7720/manifold/commit/1ca0e7605c58bcb09d796d5262e3b460677a75a0))
* **main:** release 1.10.1 ([#136](https://github.com/nonchan7720/manifold/issues/136)) ([8d84223](https://github.com/nonchan7720/manifold/commit/8d842238b2e44c9dff627e9648646259f7c69bd9))


### Documentation

* update readme ([#143](https://github.com/nonchan7720/manifold/issues/143)) ([870a7f6](https://github.com/nonchan7720/manifold/commit/870a7f69a14f6d74eefd839557c8550ffce0dc71))

## [1.10.1](https://github.com/nonchan7720/manifold/compare/v1.10.0...v1.10.1) (2026-08-26)


### Bug Fixes

* **deps:** update go patch dependencies ([#134](https://github.com/nonchan7720/manifold/issues/134)) ([8a1b9a9](https://github.com/nonchan7720/manifold/commit/8a1b9a94a18a8692f81175d0b4ea7966c809fa18))
* **deps:** update module github.com/stretchr/testify to v1.12.1 ([#129](https://github.com/nonchan7720/manifold/issues/129)) ([1410ccf](https://github.com/nonchan7720/manifold/commit/1410ccfd5499683a3bebe73669067d4c6cd5b682))


### Miscellaneous

* **deps:** update docker/setup-buildx-action action to v4.3.0 ([#130](https://github.com/nonchan7720/manifold/issues/130)) ([38263bc](https://github.com/nonchan7720/manifold/commit/38263bc41d46c20b7536a9fafdd94780e256b02d))

## [1.10.0](https://github.com/nonchan7720/manifold/compare/v1.9.0...v1.10.0) (2026-08-26)


### Features

* periodically refresh OpenAPI specs and update MCP tools ([#127](https://github.com/nonchan7720/manifold/issues/127)) ([06cd8de](https://github.com/nonchan7720/manifold/commit/06cd8decc21582abe64d86f45e76232b486dff27))


### Miscellaneous

* remove dead code identified by deadcode analysis ([#125](https://github.com/nonchan7720/manifold/issues/125)) ([970780e](https://github.com/nonchan7720/manifold/commit/970780e442bb290e9edb8d39c872ddb91ed58e04))

## [1.9.0](https://github.com/nonchan7720/manifold/compare/v1.8.0...v1.9.0) (2026-08-26)


### Features

* support for binary to application/json ([#121](https://github.com/nonchan7720/manifold/issues/121)) ([af39da7](https://github.com/nonchan7720/manifold/commit/af39da78efeb50b2632552977ee014324c57a95b))


### Bug Fixes

* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.3.14 ([#124](https://github.com/nonchan7720/manifold/issues/124)) ([ce209f9](https://github.com/nonchan7720/manifold/commit/ce209f9584f7bca7447248c6f622f7b9cf4b8ed4))
* **deps:** update module github.com/getkin/kin-openapi to v0.147.0 ([#122](https://github.com/nonchan7720/manifold/issues/122)) ([a85a915](https://github.com/nonchan7720/manifold/commit/a85a915f388d2a430d4a443ecb6d594843d91881))

## [1.8.0](https://github.com/nonchan7720/manifold/compare/v1.7.0...v1.8.0) (2026-08-25)


### Features

* WebMCP reverse gateway Phase 2a — edge token の複数バインディング ([#105](https://github.com/nonchan7720/manifold/issues/105)) ([3c69934](https://github.com/nonchan7720/manifold/commit/3c699349e0c29b079871eace1fc841eef103d701))
* WebMCP reverse gateway Phase 2a — identities config + identity 解決器 ([#104](https://github.com/nonchan7720/manifold/issues/104)) ([a406c23](https://github.com/nonchan7720/manifold/commit/a406c23ea9fdb1e6e3da5b686db8319367c8c271))
* WebMCP reverse gateway Phase 2a — remote pairing の有効化とルーティング ([#111](https://github.com/nonchan7720/manifold/issues/111)) ([176767d](https://github.com/nonchan7720/manifold/commit/176767d627db0f2ad0ef32810ec537baf6434e54))


### Bug Fixes

* **deps:** update dependency uuid to v14 ([#103](https://github.com/nonchan7720/manifold/issues/103)) ([03ca9d7](https://github.com/nonchan7720/manifold/commit/03ca9d7d1a1a1d1d00c1447e9cf3e5b9725c1f59))
* **deps:** update go patch dependencies ([#110](https://github.com/nonchan7720/manifold/issues/110)) ([02121c2](https://github.com/nonchan7720/manifold/commit/02121c22457ae2cf98a554864699d4bfe7415d13))
* **deps:** update module github.com/micahparks/jwkset to v0.11.3 ([#108](https://github.com/nonchan7720/manifold/issues/108)) ([ce911f5](https://github.com/nonchan7720/manifold/commit/ce911f5a5b81fdf2a58e81d99e9a83a347010bc9))
* **deps:** update module github.com/stretchr/testify to v1.12.0 ([#90](https://github.com/nonchan7720/manifold/issues/90)) ([4930dda](https://github.com/nonchan7720/manifold/commit/4930dda15c2a5ada01ec03831cf64d0b0e70dfc0))
* multipart form data parse ([#118](https://github.com/nonchan7720/manifold/issues/118)) ([#120](https://github.com/nonchan7720/manifold/issues/120)) ([0167c9b](https://github.com/nonchan7720/manifold/commit/0167c9bc1d0ecf83b89bd1a7de824f302b1d2b0c))
* wrap array to items object ([#116](https://github.com/nonchan7720/manifold/issues/116)) ([284ef44](https://github.com/nonchan7720/manifold/commit/284ef44a236e765600db4a681f71b2eba8dd2371))


### Miscellaneous

* **deps:** pin docker/dockerfile docker tag to ecfaec9 ([#99](https://github.com/nonchan7720/manifold/issues/99)) ([7aa33ba](https://github.com/nonchan7720/manifold/commit/7aa33ba9e009e984576f9819c18cf0ccc954ebb4))


### Documentation

* refactor README ([#112](https://github.com/nonchan7720/manifold/issues/112)) ([094aac4](https://github.com/nonchan7720/manifold/commit/094aac4a8b4326f714ef1a29d57691ed6cb61c7a))

## [1.7.0](https://github.com/nonchan7720/manifold/compare/v1.6.3...v1.7.0) (2026-08-21)


### Features

* WebMCP reverse connection gateway (pairing + static mode) ([#100](https://github.com/nonchan7720/manifold/issues/100)) ([807bc5b](https://github.com/nonchan7720/manifold/commit/807bc5b9785e061096534a6db9139373f1d65666))


### Bug Fixes

* address code review findings in CIMD resource validation ([#91](https://github.com/nonchan7720/manifold/issues/91)) ([ddd0afc](https://github.com/nonchan7720/manifold/commit/ddd0afc412f6b90793b361db8aec02edbcdf9507))
* **deps:** update go patch dependencies ([#98](https://github.com/nonchan7720/manifold/issues/98)) ([f553073](https://github.com/nonchan7720/manifold/commit/f5530737a83bcf9ab9fc495af94c906eb1ca1552))


### Miscellaneous

* **deps:** pin dependencies ([#96](https://github.com/nonchan7720/manifold/issues/96)) ([d2e4092](https://github.com/nonchan7720/manifold/commit/d2e4092dca1dffaf2422102fdead8258fef88b80))
* **deps:** pin golang docker tag to 116d58c ([#97](https://github.com/nonchan7720/manifold/issues/97)) ([3de9b98](https://github.com/nonchan7720/manifold/commit/3de9b983e503e43b11832598c180258f69a18619))
* **deps:** update grafana/otel-lgtm docker tag to v0.30.1 ([#94](https://github.com/nonchan7720/manifold/issues/94)) ([b3d6113](https://github.com/nonchan7720/manifold/commit/b3d6113204efaaeb622afe6ec6331b5966f5dbe8))

## [1.6.3](https://github.com/nonchan7720/manifold/compare/v1.6.2...v1.6.3) (2026-08-13)


### Bug Fixes

* **deps:** update all patch updates ([#83](https://github.com/nonchan7720/manifold/issues/83)) ([c6493f3](https://github.com/nonchan7720/manifold/commit/c6493f36527f624ac12a89fdad60bcfa0ac2cda5))
* **deps:** update all patch updates ([#87](https://github.com/nonchan7720/manifold/issues/87)) ([5dab075](https://github.com/nonchan7720/manifold/commit/5dab0752844f982545b844d7f42891f9f02ce40a))
* **deps:** update go minor dependencies ([#81](https://github.com/nonchan7720/manifold/issues/81)) ([8f681cf](https://github.com/nonchan7720/manifold/commit/8f681cfda1635964f1f6f2cd8a4fd72106ce747d))
* **deps:** update go-redis to v9.22.0 ([#82](https://github.com/nonchan7720/manifold/issues/82)) ([d13478e](https://github.com/nonchan7720/manifold/commit/d13478e181e28447dc1f26c0ba07e1369eea6676))
* **deps:** update module github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager to v0.3.11 ([#89](https://github.com/nonchan7720/manifold/issues/89)) ([98a2bdd](https://github.com/nonchan7720/manifold/commit/98a2bdde15fcf061a7abf8537681fccc104db0c0))
* **deps:** update module github.com/go-ozzo/ozzo-validation/v4 to v4.4.1 ([#86](https://github.com/nonchan7720/manifold/issues/86)) ([f0b0e62](https://github.com/nonchan7720/manifold/commit/f0b0e622a3698c4c28d7579b7d51ba17a1c293bf))
* **deps:** update opentelemetry ([#84](https://github.com/nonchan7720/manifold/issues/84)) ([aa6fa39](https://github.com/nonchan7720/manifold/commit/aa6fa39d6f33c04643adce233e23b83dd0cf9f21))


### Code Refactoring

* download content handler ([#88](https://github.com/nonchan7720/manifold/issues/88)) ([a522d8b](https://github.com/nonchan7720/manifold/commit/a522d8bc04d5cb373ea0dbc73ef33bb0d868429a))

## [1.6.2](https://github.com/nonchan7720/manifold/compare/v1.6.1...v1.6.2) (2026-08-08)


### Bug Fixes

* **deps:** update all patch updates ([#76](https://github.com/nonchan7720/manifold/issues/76)) ([59f94af](https://github.com/nonchan7720/manifold/commit/59f94affb4d431244fd20e0322690cf13d4ee596))
* **deps:** update all patch updates ([#78](https://github.com/nonchan7720/manifold/issues/78)) ([3062899](https://github.com/nonchan7720/manifold/commit/3062899e05bc3d1299930dff2bb49b70a72ec287))
* **deps:** update module github.com/compose-spec/compose-go/v2 to v2.14.0 ([#79](https://github.com/nonchan7720/manifold/issues/79)) ([d4906aa](https://github.com/nonchan7720/manifold/commit/d4906aa98020f8e92072bd80497d2b625d71b080))
* **deps:** update module github.com/getkin/kin-openapi to v0.145.0 ([#69](https://github.com/nonchan7720/manifold/issues/69)) ([4214527](https://github.com/nonchan7720/manifold/commit/421452750d5250f989d651ee374bb685c5fe51c3))
* secure http client ([#73](https://github.com/nonchan7720/manifold/issues/73)) ([426912b](https://github.com/nonchan7720/manifold/commit/426912b13ffea9d58e15a1caeabe6d6f9cb60ebb))


### Miscellaneous

* **deps:** update docker/login-action action to v4.5.2 ([#75](https://github.com/nonchan7720/manifold/issues/75)) ([cb89b19](https://github.com/nonchan7720/manifold/commit/cb89b19c81bb9e1aefe2baefd3f58d3f0d919bdb))
* **deps:** update docker/login-action action to v4.6.0 ([#77](https://github.com/nonchan7720/manifold/issues/77)) ([c10997c](https://github.com/nonchan7720/manifold/commit/c10997c610cf3ef06856991686f164e19a9fbec6))
* **deps:** update github-actions (major) ([#45](https://github.com/nonchan7720/manifold/issues/45)) ([6a2b244](https://github.com/nonchan7720/manifold/commit/6a2b244300e58dde7e1c486e56623435deb8ea89))
* **deps:** update grafana/otel-lgtm docker tag to v0.29.2 ([#26](https://github.com/nonchan7720/manifold/issues/26)) ([db71580](https://github.com/nonchan7720/manifold/commit/db71580c220282decc86b368ccaffabfd39cb89e))
* **deps:** update grafana/otel-lgtm docker tag to v0.30.0 ([#80](https://github.com/nonchan7720/manifold/issues/80)) ([d09f857](https://github.com/nonchan7720/manifold/commit/d09f8574b61c2d779bf036976714f31772f9b43c))

## [1.6.1](https://github.com/nonchan7720/manifold/compare/v1.6.0...v1.6.1) (2026-08-03)


### Bug Fixes

* gofmt and golines ([#71](https://github.com/nonchan7720/manifold/issues/71)) ([e24ad63](https://github.com/nonchan7720/manifold/commit/e24ad63658c7f8eb09caa827a62347f7fc25dffc))

## [1.6.0](https://github.com/nonchan7720/manifold/compare/v1.5.1...v1.6.0) (2026-08-01)


### Features

* resource_link の Content-Type を実体から判定して載せる ([#68](https://github.com/nonchan7720/manifold/issues/68)) ([7a07899](https://github.com/nonchan7720/manifold/commit/7a078996c1910047f129d4dd7f7a64b7717d8cc3))


### Bug Fixes

* **deps:** update github.com/modelcontextprotocol/go-sdk to v1.7.0 ([#66](https://github.com/nonchan7720/manifold/issues/66)) ([0a64ef2](https://github.com/nonchan7720/manifold/commit/0a64ef2e5cefbbb43af0ef7f256cdfd17875300d))

## [1.5.1](https://github.com/nonchan7720/manifold/compare/v1.5.0...v1.5.1) (2026-08-01)


### Bug Fixes

* **ci:** use a defined variable in the MCP Registry transport URL ([#64](https://github.com/nonchan7720/manifold/issues/64)) ([376ab1b](https://github.com/nonchan7720/manifold/commit/376ab1b98f27af64a820c9e66e7d196ee76fd732))

## [1.5.0](https://github.com/nonchan7720/manifold/compare/v1.4.0...v1.5.0) (2026-08-01)


### Features

* **renovate:** auto-merge patch updates when CI passes ([#63](https://github.com/nonchan7720/manifold/issues/63)) ([a1495fa](https://github.com/nonchan7720/manifold/commit/a1495fafa9a8cdfce39c05077ed82b363dfce364))


### Bug Fixes

* **deps:** update all patch updates ([#47](https://github.com/nonchan7720/manifold/issues/47)) ([bf73cb8](https://github.com/nonchan7720/manifold/commit/bf73cb8a8c7028871ca0b08c4ddb551409a8535d))
* **deps:** update go minor dependencies ([#60](https://github.com/nonchan7720/manifold/issues/60)) ([67ea4cc](https://github.com/nonchan7720/manifold/commit/67ea4cccb2403a4e898d800b195f9392cee3537c))
* **deps:** update kin-openapi and grpc to patch security vulnerabilities ([#59](https://github.com/nonchan7720/manifold/issues/59)) ([d87eec1](https://github.com/nonchan7720/manifold/commit/d87eec158031f29e2ae22356a79b1963bfe60873))


### Documentation

* add English README, community health files, and runnable examples ([#57](https://github.com/nonchan7720/manifold/issues/57)) ([cab9292](https://github.com/nonchan7720/manifold/commit/cab9292b8f5a11170171301e942d7aa375992d03))

## [1.4.0](https://github.com/nonchan7720/manifold/compare/v1.3.0...v1.4.0) (2026-07-31)


### Features

* add healthz path ([#55](https://github.com/nonchan7720/manifold/issues/55)) ([69ebbfb](https://github.com/nonchan7720/manifold/commit/69ebbfb1196dfc609c3f429b95b96b6b424fae55))

## [1.3.0](https://github.com/nonchan7720/manifold/compare/v1.2.1...v1.3.0) (2026-07-31)


### Features

* add resource link support ([#30](https://github.com/nonchan7720/manifold/issues/30)) ([e48c0d5](https://github.com/nonchan7720/manifold/commit/e48c0d5a1df80b67470c020cf5ecc95e086fa422))
* alias download handler ([#41](https://github.com/nonchan7720/manifold/issues/41)) ([cb8cc23](https://github.com/nonchan7720/manifold/commit/cb8cc23d230b4dc4c6f4d5b455adb8145ea7e1a7))
* support inmemory ([#53](https://github.com/nonchan7720/manifold/issues/53)) ([c2f734b](https://github.com/nonchan7720/manifold/commit/c2f734bf44e5d633042caa92a24b9b6a470488a7))
* Token Exchange対応とMCPバックエンド認証方式の統合 ([#35](https://github.com/nonchan7720/manifold/issues/35)) ([0df35cd](https://github.com/nonchan7720/manifold/commit/0df35cd086b0bfa3d6eec9d62a25ce2432760bab))


### Bug Fixes

* **deps:** update go-redis to v9.21.0 ([#28](https://github.com/nonchan7720/manifold/issues/28)) ([13ffcbc](https://github.com/nonchan7720/manifold/commit/13ffcbc4831858b2ede00db7d7abef0ac5a17521))
* **deps:** update module github.com/compose-spec/compose-go/v2 to v2.13.0 ([#31](https://github.com/nonchan7720/manifold/issues/31)) ([eed6a5a](https://github.com/nonchan7720/manifold/commit/eed6a5a38513cd8dc4b048db085b9045aba774b1))
* **deps:** update module github.com/getkin/kin-openapi to v0.142.0 ([#29](https://github.com/nonchan7720/manifold/issues/29)) ([c2f754f](https://github.com/nonchan7720/manifold/commit/c2f754fa0b194485e004ff061e08979f5618b372))
* **deps:** update module github.com/modelcontextprotocol/go-sdk to v1.6.1 ([#32](https://github.com/nonchan7720/manifold/issues/32)) ([3671ec1](https://github.com/nonchan7720/manifold/commit/3671ec18344b53e86afbf86de15c93a17a798f0a))
* **deps:** update module modernc.org/sqlite to v1.53.0 ([#36](https://github.com/nonchan7720/manifold/issues/36)) ([f05093d](https://github.com/nonchan7720/manifold/commit/f05093d092b66d9abfba0a9fb15358d17cfb5184))
* **deps:** update opentelemetry ([#37](https://github.com/nonchan7720/manifold/issues/37)) ([4f8a6ca](https://github.com/nonchan7720/manifold/commit/4f8a6caf03b60253201e87363ede8984b6cabd53))
* parameter rename and file upload support and nested parameters ([#21](https://github.com/nonchan7720/manifold/issues/21)) ([5387561](https://github.com/nonchan7720/manifold/commit/5387561059916df7c1b304662138809bc0e3ce9e))


### Miscellaneous

* Configure Renovate ([#23](https://github.com/nonchan7720/manifold/issues/23)) ([c7729fa](https://github.com/nonchan7720/manifold/commit/c7729fa3ee6d235a7ffe331352946d2ce78f806d))
* **deps:** update github-actions (major) ([#38](https://github.com/nonchan7720/manifold/issues/38)) ([86c112f](https://github.com/nonchan7720/manifold/commit/86c112f9149a309e68ebbe636f517507af9e84f2))


### Documentation

* READMEにLiteLLMへのインスピレーションを追記 ([#18](https://github.com/nonchan7720/manifold/issues/18)) ([115547b](https://github.com/nonchan7720/manifold/commit/115547b19486796667f6239e4c93620781575188))
* Update README with new features and configuration options ([#42](https://github.com/nonchan7720/manifold/issues/42)) ([1c405cc](https://github.com/nonchan7720/manifold/commit/1c405ccc6ec26ec397c0e0d3b5409348d9570d73))


### Code Refactoring

* 404 page ([#43](https://github.com/nonchan7720/manifold/issues/43)) ([f1791f1](https://github.com/nonchan7720/manifold/commit/f1791f1d53c3b9a2bdd3cc95ebdb5759bab25aed))

## [1.2.1](https://github.com/nonchan7720/manifold/compare/v1.2.0...v1.2.1) (2026-04-19)


### Bug Fixes

* config ([#17](https://github.com/nonchan7720/manifold/issues/17)) ([17c0f06](https://github.com/nonchan7720/manifold/commit/17c0f06cd172f2c565b49142988f9ca64a17885a))
* issue metadata ([#14](https://github.com/nonchan7720/manifold/issues/14)) ([81574a8](https://github.com/nonchan7720/manifold/commit/81574a89bdb325b65bcc6405051cb7ff170b9073))


### Code Refactoring

* add trace span ([#16](https://github.com/nonchan7720/manifold/issues/16)) ([a420d3a](https://github.com/nonchan7720/manifold/commit/a420d3a1f1240ff4a3257d8a651d5b2f79d0359c))

## [1.2.0](https://github.com/nonchan7720/manifold/compare/v1.1.1...v1.2.0) (2026-04-13)


### Features

* mcp list and support for claude code DCR ([#13](https://github.com/nonchan7720/manifold/issues/13)) ([c317fdc](https://github.com/nonchan7720/manifold/commit/c317fdc62c182ee7007d4519a9c3cdc7a095665a))


### Bug Fixes

* **auth:** fix OAuth2 security vulnerabilities (Critical + High) ([#11](https://github.com/nonchan7720/manifold/issues/11)) ([edff658](https://github.com/nonchan7720/manifold/commit/edff6589169c1683a5b8aea8a3247b66c84a0513))

## [1.1.1](https://github.com/nonchan7720/manifold/compare/v1.1.0...v1.1.1) (2026-04-12)


### Bug Fixes

* auth server oauth2.1 proxy ([#9](https://github.com/nonchan7720/manifold/issues/9)) ([d98e972](https://github.com/nonchan7720/manifold/commit/d98e9725f29b4bc963076ba15376e3137b1d9834))

## [1.1.0](https://github.com/nonchan7720/manifold/compare/v1.0.0...v1.1.0) (2026-04-11)


### Features

* support for sqlite ([#6](https://github.com/nonchan7720/manifold/issues/6)) ([ed1b532](https://github.com/nonchan7720/manifold/commit/ed1b532a4a81e44ad54eadc118f71283daf00f95))


### Bug Fixes

* lint and test ([#3](https://github.com/nonchan7720/manifold/issues/3)) ([5cd6d43](https://github.com/nonchan7720/manifold/commit/5cd6d432c0808d4134a619076bc85f0e94e466c2))


### Documentation

* Update README ([#7](https://github.com/nonchan7720/manifold/issues/7)) ([c75511e](https://github.com/nonchan7720/manifold/commit/c75511e55f1aee72cbdf5f2f1937e22ef7a545df))


### Code Refactoring

* add test code ([#5](https://github.com/nonchan7720/manifold/issues/5)) ([eb1ad0c](https://github.com/nonchan7720/manifold/commit/eb1ad0c120fbf768f0fd529b9ae77b82d60292b6))

## 1.0.0 (2026-04-10)


### Features

* pre release ([#1](https://github.com/nonchan7720/manifold/issues/1)) ([21a8d78](https://github.com/nonchan7720/manifold/commit/21a8d787bd5a7d77dd5518c229a8bdc3e363146a))
