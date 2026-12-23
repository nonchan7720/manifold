package config

// BackendURLs は、設定に書かれたバックエンドと、呼び出しを判定するサービス（ガードレール・OPA・
// identity の introspection）の URL を返す。ログとトレースでパスを伏せるために使う（パスに API キーを
// 含むものがある）。空の値と、URL でない spec（ファイルのパス）も含みうる。
//
// OAuth の authURL・tokenURL と jwksURL は含めない。パスに秘匿値を置くものではなく、伏せると
// ログインの失敗を調べにくくなる。
func (c *Config) BackendURLs() []string {
	var urls []string
	addAgent := func(agent *Agent) {
		if agent == nil {
			return
		}
		urls = append(urls, agent.URL)
		if agent.TokenExchange != nil {
			urls = append(urls, agent.TokenExchange.URL)
		}
	}
	for _, srv := range c.MCPServer {
		urls = append(urls, srv.URL, srv.BaseURL, srv.Spec)
		if srv.Prompts != nil {
			urls = append(urls, srv.Prompts.URL)
		}
		if srv.TokenExchange != nil {
			urls = append(urls, srv.TokenExchange.URL)
		}
		for _, agent := range srv.Agents {
			addAgent(agent)
		}
	}
	for _, agent := range c.Agents {
		addAgent(agent)
	}
	for _, profile := range c.Identities {
		if profile != nil {
			urls = append(urls, profile.URL)
		}
	}
	return append(urls, c.Guardrail.URL, c.Authz.OPAURL)
}
