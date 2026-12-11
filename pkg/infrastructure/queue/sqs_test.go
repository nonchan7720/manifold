package queue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/nonchan7720/manifold/pkg/domain/toolmetrics"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"
)

type fakeSQS struct {
	inputs []*sqs.SendMessageBatchInput
	out    *sqs.SendMessageBatchOutput
	err    error
}

func (f *fakeSQS) SendMessageBatch(
	_ context.Context, in *sqs.SendMessageBatchInput, _ ...func(*sqs.Options),
) (*sqs.SendMessageBatchOutput, error) {
	f.inputs = append(f.inputs, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.out != nil {
		return f.out, nil
	}
	return &sqs.SendMessageBatchOutput{}, nil
}

func events(n int) []*toolmetrics.Event {
	es := make([]*toolmetrics.Event, n)
	for i := range es {
		es[i] = &toolmetrics.Event{
			MessageId: string(rune('a' + i)),
			Tool:      "t",
			Status:    toolmetrics.StatusSuccess,
			Duration:  durationpb.New(0),
		}
	}
	return es
}

func TestSQSPublisher_ChunksIntoBatchesOfTen(t *testing.T) {
	f := &fakeSQS{}
	p := NewSQSPublisher(f, "https://sqs.example/queue", "")

	require.NoError(t, p.Publish(t.Context(), events(11)))
	require.Len(t, f.inputs, 2)
	require.Len(t, f.inputs[0].Entries, 10)
	require.Len(t, f.inputs[1].Entries, 1)
	require.Equal(t, "https://sqs.example/queue", aws.ToString(f.inputs[0].QueueUrl))

	entry := f.inputs[0].Entries[0]
	got := &toolmetrics.Event{}
	require.NoError(t, protojson.Unmarshal([]byte(aws.ToString(entry.MessageBody)), got))
	require.Equal(t, "a", got.GetMessageId())
	require.Equal(t, toolmetrics.StatusSuccess, got.GetStatus())
	require.Nil(t, entry.MessageGroupId, "standard queue sets no group")
	require.Equal(t, "manifold.toolmetrics.v1.ToolCallEvent",
		aws.ToString(entry.MessageAttributes[SQSAttributeSchema].StringValue))
	require.Equal(t, toolmetrics.ContentType,
		aws.ToString(entry.MessageAttributes[SQSAttributeContentType].StringValue))
	require.Equal(t, "a", aws.ToString(entry.MessageAttributes[SQSAttributeMessageID].StringValue))
}

func TestSQSPublisher_FIFOSetsGroupAndDeduplicationID(t *testing.T) {
	f := &fakeSQS{}
	p := NewSQSPublisher(f, "https://sqs.example/queue.fifo", "manifold")

	require.NoError(t, p.Publish(t.Context(), events(2)))
	entry := f.inputs[0].Entries[1]
	require.Equal(t, "manifold", aws.ToString(entry.MessageGroupId))
	require.Equal(t, "b", aws.ToString(entry.MessageDeduplicationId))
}

func TestSQSPublisher_ReportsFailedEntries(t *testing.T) {
	f := &fakeSQS{out: &sqs.SendMessageBatchOutput{
		Failed: []types.BatchResultErrorEntry{{Id: aws.String("0"), Code: aws.String("Throttled")}},
	}}
	err := NewSQSPublisher(f, "q", "").Publish(t.Context(), events(1))
	require.ErrorContains(t, err, "1 of 1 entries failed")
	require.ErrorContains(t, err, "Throttled")
}

func TestSQSPublisher_ContinuesAfterFailedChunk(t *testing.T) {
	f := &fakeSQS{err: errors.New("boom")}
	err := NewSQSPublisher(f, "q", "").Publish(t.Context(), events(15))
	require.ErrorContains(t, err, "boom")
	require.Len(t, f.inputs, 2, "every chunk is attempted")
}

// SQS は U+FFFE / U+FFFF を本文に許さない（恒久的に拒否され、再試行し続けて
// Recorder が止まる）。JSON のエスケープにして送り、デコード後の値は変えない。
func TestSQSPublisher_EscapesCharactersSQSRejects(t *testing.T) {
	f := &fakeSQS{}
	e := &toolmetrics.Event{MessageId: "a", Tool: "x\uFFFEy\uFFFFz"}
	require.NoError(t, NewSQSPublisher(f, "q", "").Publish(t.Context(), []*toolmetrics.Event{e}))

	body := aws.ToString(f.inputs[0].Entries[0].MessageBody)
	require.NotContains(t, body, "\uFFFE")
	require.NotContains(t, body, "\uFFFF")
	require.Contains(t, body, `\ufffe`)
	require.Contains(t, body, `\uffff`)
	got := &toolmetrics.Event{}
	require.NoError(t, protojson.Unmarshal([]byte(body), got))
	require.Equal(t, "x\uFFFEy\uFFFFz", got.GetTool())
}

// worstCaseEvent は各文字列フィールドを上限まで埋め、JSON で最も膨らむ文字
// （\u0001 の 6 バイトになる制御文字）で構成したイベント。
func worstCaseEvent(id string) *toolmetrics.Event {
	field := strings.Repeat("\x01", toolmetrics.MaxFieldLength)
	return &toolmetrics.Event{
		MessageId:    id,
		Server:       field,
		Service:      field,
		Tool:         field,
		User:         field,
		Status:       toolmetrics.StatusError,
		Duration:     durationpb.New(0),
		ErrorCode:    -32603,
		ErrorMessage: strings.Repeat("\x01", toolmetrics.MaxErrorMessageLength),
		TraceId:      strings.Repeat("f", 32),
	}
}

// docs/tool-metrics.md は SQS キューの MaximumMessageSize に 32KiB 以上を求めている。どの
// イベントも 1 件でそれに収まること（各フィールドの切り詰めで保証する）を確かめる。
func TestSQSPublisher_WorstCaseMessageFits32KiB(t *testing.T) {
	entry, err := NewSQSPublisher(nil, "q", "group").entry(worstCaseEvent(uuidLike(0)))
	require.NoError(t, err)
	require.LessOrEqual(t, sqsEntrySize(entry), 32*1024)
}

func TestSQSPublisher_SplitsBatchesByTotalSize(t *testing.T) {
	es := make([]*toolmetrics.Event, 10)
	for i := range es {
		es[i] = worstCaseEvent(uuidLike(i))
	}
	f := &fakeSQS{}
	require.NoError(t, NewSQSPublisher(f, "q", "").Publish(t.Context(), es))

	require.Greater(t, len(f.inputs), 1, "10 worst-case events exceed one batch's size limit")
	sent := 0
	for _, in := range f.inputs {
		total := 0
		for i, entry := range in.Entries {
			require.Equal(t, strconv.Itoa(i), aws.ToString(entry.Id), "ids are unique per batch")
			total += sqsEntrySize(entry)
		}
		require.LessOrEqual(t, total, sqsMaxBatchBytes)
		sent += len(in.Entries)
	}
	require.Equal(t, 10, sent)
}

func uuidLike(i int) string {
	return fmt.Sprintf("0199a1b2-3c4d-7e5f-8a9b-%012d", i)
}
