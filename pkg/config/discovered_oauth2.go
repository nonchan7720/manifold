package config

import "sync"

// discoveredOAuth2 は OAuth 2.1 自動検出の結果を Server ごとに保持する。
// キーは *Server、値は *OAuth2。
//
// 設定ファイルから読んだ Server.OAuth2 は起動後に書き換えない。実行時に検出した
// 結果をフィールドへ書き込むと、同じ *Server を共有する AuthHandler / MCPHandler /
// MCPBackendClient の読み取りとデータ競合になる。Server は値レシーバのメソッドを
// 持つため構造体に mutex / atomic を持たせられず（copylocks）、パッケージ内の
// sync.Map に逃がしている。
var discoveredOAuth2 sync.Map

// EffectiveOAuth2 は実行時に有効な上流 OAuth2 設定を返す。
// 設定の OAuth2 があればそれを、無ければ自動検出の結果を、どちらも無ければ nil を返す。
// 並行に呼んでよい。
func (s *Server) EffectiveOAuth2() *OAuth2 {
	if s == nil {
		return nil
	}
	if s.OAuth2 != nil {
		return s.OAuth2
	}
	if v, ok := discoveredOAuth2.Load(s); ok {
		o, _ := v.(*OAuth2)
		return o
	}
	return nil
}

// SetDiscoveredOAuth2 は自動検出で得た上流 OAuth2 設定を記録する。
// Server.OAuth2 は書き換えない。並行に呼んでよい。
func (s *Server) SetDiscoveredOAuth2(o *OAuth2) {
	if s == nil || o == nil {
		return
	}
	discoveredOAuth2.Store(s, o)
}
