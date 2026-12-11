// Package toolmetrics は tools/call 1 回ごとのイベント（domain/toolmetrics.Event）を
// メモリ上にバッファし、キューサービスへ非同期で送信する（Recorder）。キューが
// 遅い・止まっている場合でもイベントは黙って破棄しない（送れないものは error ログに残す）。
package toolmetrics
