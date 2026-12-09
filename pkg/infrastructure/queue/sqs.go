// Package queue はキューサービスを使った toolmetrics.Publisher の実装。
package queue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/nonchan7720/manifold/pkg/domain/toolmetrics"
)

// SendMessageBatch の 1 リクエストあたりの上限。sqsMaxBatchBytes は全エントリの
// 本文とメッセージ属性の合計バイト数の上限で、キューの設定や AWS 側の上限の
// 引き上げに関係なく通る、従来の上限（256KiB）を使う。
const (
	sqsMaxBatchEntries = 10
	sqsMaxBatchBytes   = 256 * 1024
)

// sqsBodyReplacer は SQS がメッセージ本文に許さない文字を JSON のエスケープに
// 置き換える。SQS が受け付けるのは #x9 | #xA | #xD | #x20-#xD7FF | #xE000-#xFFFD |
// #x10000-#x10FFFF で、protojson は U+0020 未満をエスケープするが、正しい UTF-8 の
// U+FFFE / U+FFFF はそのまま出力する。JSON の構造部分は ASCII なので、これらは
// 文字列の中にしか現れず、エスケープしてもデコード後の値は変わらない。
var sqsBodyReplacer = strings.NewReplacer("\uFFFE", `\ufffe`, "\uFFFF", `\uffff`)

// SQS メッセージ属性の名前。
const (
	// SQSAttributeSchema は本文の型の完全修飾名（toolmetrics.SchemaName）。
	SQSAttributeSchema = "schema"
	// SQSAttributeContentType は本文の形式（toolmetrics.ContentType）。
	SQSAttributeContentType = "contentType"
	// SQSAttributeMessageID は本文の message_id。受信側が本文を解析せずに
	// 重複（再送・再配信）を判定できるようにする。
	SQSAttributeMessageID = "messageId"
)

// SQSSendMessageBatchAPI は SQSPublisher が使う *sqs.Client のメソッド。
type SQSSendMessageBatchAPI interface {
	SendMessageBatch(
		ctx context.Context, params *sqs.SendMessageBatchInput, optFns ...func(*sqs.Options),
	) (*sqs.SendMessageBatchOutput, error)
}

// SQSPublisher はイベント 1 件を、本文がイベントの protojson である SQS メッセージ
// 1 件として送る。SendMessageBatch で最大 10 件ずつ送信する。メッセージ属性
// SQSAttributeSchema / SQSAttributeContentType に本文のスキーマ名と形式を付ける。
type SQSPublisher struct {
	client         SQSSendMessageBatchAPI
	queueURL       string
	messageGroupID string
}

var _ toolmetrics.Publisher = (*SQSPublisher)(nil)

// NewSQSPublisher は queueURL 宛ての Publisher を作る。messageGroupID が空でない
// 場合は FIFO キュー向けとして全メッセージに設定し、メッセージ ID を
// MessageDeduplicationId に使う。
func NewSQSPublisher(
	client SQSSendMessageBatchAPI, queueURL, messageGroupID string,
) *SQSPublisher {
	return &SQSPublisher{client: client, queueURL: queueURL, messageGroupID: messageGroupID}
}

func (p *SQSPublisher) Publish(ctx context.Context, events []*toolmetrics.Event) error {
	entries := make([]types.SendMessageBatchRequestEntry, 0, len(events))
	sizes := make([]int, 0, len(events))
	for _, e := range events {
		entry, err := p.entry(e)
		if err != nil {
			return err
		}
		entries = append(entries, entry)
		sizes = append(sizes, sqsEntrySize(entry))
	}

	// 件数（10 件）と合計バイト数（sqsMaxBatchBytes）の両方に収まるよう分割する。
	// イベントの各フィールドは切り詰めてある（toolmetrics.MaxFieldLength）ので、
	// 1 件で上限を超えることはない。
	var errs []error
	for start := 0; start < len(entries); {
		end, total := start, 0
		for end < len(entries) && end-start < sqsMaxBatchEntries &&
			(end == start || total+sizes[end] <= sqsMaxBatchBytes) {
			total += sizes[end]
			end++
		}
		if err := p.sendBatch(ctx, entries[start:end]); err != nil {
			errs = append(errs, err)
		}
		start = end
	}
	return errors.Join(errs...)
}

// entry は e を SendMessageBatch のエントリにする（Id は sendBatch が振る）。
func (p *SQSPublisher) entry(e *toolmetrics.Event) (types.SendMessageBatchRequestEntry, error) {
	body, err := toolmetrics.Marshal(e)
	if err != nil {
		return types.SendMessageBatchRequestEntry{}, fmt.Errorf(
			"marshal tool metrics event: %w", err,
		)
	}
	entry := types.SendMessageBatchRequestEntry{
		MessageBody: aws.String(sqsBodyReplacer.Replace(string(body))),
		MessageAttributes: map[string]types.MessageAttributeValue{
			SQSAttributeSchema:      sqsStringAttribute(toolmetrics.SchemaName),
			SQSAttributeContentType: sqsStringAttribute(toolmetrics.ContentType),
			SQSAttributeMessageID:   sqsStringAttribute(e.GetMessageId()),
		},
	}
	if p.messageGroupID != "" {
		entry.MessageGroupId = aws.String(p.messageGroupID)
		entry.MessageDeduplicationId = aws.String(e.GetMessageId())
	}
	return entry, nil
}

func sqsStringAttribute(v string) types.MessageAttributeValue {
	return types.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(v)}
}

// sqsEntrySize は SQS がメッセージサイズとして数えるバイト数（本文と、各属性の
// 名前・データ型・値の合計）。
func sqsEntrySize(entry types.SendMessageBatchRequestEntry) int {
	n := len(aws.ToString(entry.MessageBody))
	for name, v := range entry.MessageAttributes {
		n += len(name) + len(aws.ToString(v.DataType)) + len(aws.ToString(v.StringValue))
	}
	return n
}

func (p *SQSPublisher) sendBatch(
	ctx context.Context, entries []types.SendMessageBatchRequestEntry,
) error {
	for i := range entries {
		entries[i].Id = aws.String(strconv.Itoa(i))
	}
	out, err := p.client.SendMessageBatch(ctx, &sqs.SendMessageBatchInput{
		QueueUrl: aws.String(p.queueURL),
		Entries:  entries,
	})
	if err != nil {
		return fmt.Errorf("sqs SendMessageBatch: %w", err)
	}
	if len(out.Failed) > 0 {
		f := out.Failed[0]
		return fmt.Errorf("sqs SendMessageBatch: %d of %d entries failed (first: %s: %s)",
			len(out.Failed), len(entries), aws.ToString(f.Code), aws.ToString(f.Message))
	}
	return nil
}

func (p *SQSPublisher) Close() error { return nil }
