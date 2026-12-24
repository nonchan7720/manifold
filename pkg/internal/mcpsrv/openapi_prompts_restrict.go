package mcpsrv

import (
	"fmt"
	"text/template"
	"text/template/parse"
)

// restrictTemplates は、テンプレートの展開に掛かる時間とメモリが、定義ドキュメントと引数の
// 大きさに比例する範囲に収まることを確かめる。url から取得したドキュメントに使う。
//
// text/template の展開は途中で止められず、maxPromptSize は出力しか制限しない。出力せずに
// 回り続ける range や、変数を倍々に伸ばす printf を書かれると、prompts/get 1 回で CPU や
// メモリを使い切れる。そこで、繰り返す構文（range とテンプレートの呼び出し）と、値を大きく
// できる関数を認めない。
//
// file のドキュメントは運用者が置いたものなので、制限しない。
func (s *promptSet) restrictTemplates() error {
	for name, p := range s.byName {
		for i, msg := range p.messages {
			if err := restrictTemplate(msg.template); err != nil {
				return fmt.Errorf("prompt %q: messages[%d]: %w", name, i, err)
			}
		}
	}
	return nil
}

func restrictTemplate(tmpl *template.Template) error {
	for _, t := range tmpl.Templates() {
		if t.Tree == nil || t.Root == nil {
			continue
		}
		if err := restrictNode(t.Root); err != nil {
			return err
		}
	}
	return nil
}

// restrictedTemplateFunc は、url のドキュメントで使える組み込み関数かを返す。どれも、結果が
// 引数より大きくならない。
func restrictedTemplateFunc(name string) bool {
	switch name {
	case "and", "or", "not", "eq", "ne", "lt", "le", "gt", "ge", "index", "len", "slice":
		return true
	}
	return false
}

func restrictNode(node parse.Node) error {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		for _, child := range n.Nodes {
			if err := restrictNode(child); err != nil {
				return err
			}
		}
	case *parse.ActionNode:
		return restrictNode(n.Pipe)
	case *parse.IfNode:
		return restrictBranch(&n.BranchNode)
	case *parse.WithNode:
		return restrictBranch(&n.BranchNode)
	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			for _, arg := range cmd.Args {
				if err := restrictNode(arg); err != nil {
					return err
				}
			}
		}
	case *parse.ChainNode:
		return restrictNode(n.Node)
	case *parse.IdentifierNode:
		if !restrictedTemplateFunc(n.Ident) {
			return fmt.Errorf(
				"function %q is not allowed in a document fetched from a url",
				n.Ident,
			)
		}
	case *parse.TextNode, *parse.CommentNode, *parse.DotNode, *parse.FieldNode,
		*parse.VariableNode, *parse.StringNode, *parse.NumberNode, *parse.BoolNode, *parse.NilNode:
	default: // range とテンプレートの呼び出し
		return fmt.Errorf("%q is not allowed in a document fetched from a url", node)
	}
	return nil
}

func restrictBranch(n *parse.BranchNode) error {
	if err := restrictNode(n.Pipe); err != nil {
		return err
	}
	if err := restrictNode(n.List); err != nil {
		return err
	}
	return restrictNode(n.ElseList)
}
