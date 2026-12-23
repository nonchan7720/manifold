package config

// BackendURLs は、設定に書かれたバックエンドの URL を返す。ログとトレースでパスを伏せるために使う
// （パスに API キーを含むバックエンドがある）。空の値と、URL でない spec（ファイルのパス）も含みうる。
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
	return urls
}
