package middleware

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// extensionOriginSchemes はブラウザ拡張の Origin のスキーム。拡張のページと
// service worker は、この形の Origin で fetch / WebSocket を送る。
var extensionOriginSchemes = map[string]struct{}{
	"chrome-extension":     {},
	"moz-extension":        {},
	"safari-web-extension": {},
}

// IsWebPageOrigin は r がブラウザで開いた Web ページから送られたかを返す。
//
// ブラウザは、別オリジンへの POST と WebSocket に必ず Origin を付け、ページのスクリプトは
// その値を書き換えられない。Origin が無いリクエスト（MCP クライアントや CLI などブラウザ
// 以外）と、拡張のスキームの Origin は Web ページではない。それ以外（http / https、
// サンドボックス化された iframe の "null"、解釈できない値）はすべて Web ページとして扱う。
//
// 同一オリジン（Origin のホストがリクエストの Host と同じ）も区別しない。ゲートウェイは
// ページを配信しないので正当な同一オリジンのページは無く、Host を比べるだけでは
// DNS rebinding（攻撃者のホスト名をゲートウェイの IP に解決させる）を防げない。
func IsWebPageOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return true
	}
	_, isExtension := extensionOriginSchemes[strings.ToLower(u.Scheme)]
	return !isExtension
}

// RejectWebPageOrigin は r が Web ページから送られていれば 403 を書いて true を返す。
// 利用者のブラウザが開いた任意のサイトから、ループバックや社内網のゲートウェイへ
// 届いてはならないエンドポイント（拡張とデバイスのアプリ専用の /edge/*、未認証の reverse サーバー）で使う。
func RejectWebPageOrigin(w http.ResponseWriter, r *http.Request) bool {
	if !IsWebPageOrigin(r) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "forbidden_origin"})
	return true
}
