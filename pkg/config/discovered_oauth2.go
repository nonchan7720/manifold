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

// SetDiscoveredOAuth2 は自動検出で得た上流 OAuth2 設定を記録し、実際に採用された値を返す。
// 最初に記録した値が勝ち、以後の呼び出しは記録済みの値を返して o を捨てる。
// 初回の検出が並行に走ると、それぞれが DCR で別の上流クライアントを登録しうる。後勝ちで
// 上書きすると、先に始めたログインの認可コード（旧クライアント向け）を、コールバックで
// 新しいクライアントで交換しようとして失敗するため、全員が同じ値を使うようにする。
// 設定の OAuth2 があればそれを返す（Server.OAuth2 は書き換えない）。並行に呼んでよい。
func (s *Server) SetDiscoveredOAuth2(o *OAuth2) *OAuth2 {
	if s == nil {
		return nil
	}
	if s.OAuth2 != nil {
		return s.OAuth2
	}
	if o == nil {
		return s.EffectiveOAuth2()
	}
	v, _ := discoveredOAuth2.LoadOrStore(s, o)
	winner, _ := v.(*OAuth2)
	return winner
}
