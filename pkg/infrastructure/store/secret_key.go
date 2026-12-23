package store

import (
	"crypto/sha256"
	"encoding/hex"
)

// hashedSecretKeyPrefix は SecretKey のキーの先頭。旧形式のキー（prefix + 秘匿値）は
// 用途ごとの prefix で始まるため、これで始まることはない。
const hashedSecretKeyPrefix = "sha256/"

// SecretKey は秘匿値 secret（トークン、認可コード、state、ペアリングコードなど）を
// そのまま含まないストアキーを返す。
//
// キーはストア層のスパン・Redis のコマンド・永続化されたデータ（RDB/AOF・SQLite ファイル）に
// 平文で現れるため、SHA-256 にしてから使う。値は受け取った秘匿値から毎回計算できるので、
// ハッシュにしても引き当てられる。
//
// 旧形式のキー（prefix + 秘匿値）とは先頭を変えて名前空間を分ける。prefix の後ろに
// ハッシュを続ける形だと、ハッシュ済みキーの後半を秘匿値として送ったとき、旧形式への
// フォールバックで同じキーに当たってしまう。
func SecretKey(prefix, secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return SecretKeyPrefix(prefix) + hex.EncodeToString(sum[:])
}

// SecretKeyPrefix は prefix に属する SecretKey のキーすべてに共通する先頭を返す。
func SecretKeyPrefix(prefix string) string {
	return hashedSecretKeyPrefix + prefix
}
