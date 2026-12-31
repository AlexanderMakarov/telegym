package mock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	nethtml "golang.org/x/net/html"
)

func doRichTestPOST(t *testing.T, srv *Server, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSendRichMessageValidation(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"html", `{"chat_id":42,"rich_message":{"html":"<p>hi</p>"}}`, http.StatusOK},
		{"markdown", `{"chat_id":42,"rich_message":{"markdown":"# hi"}}`, http.StatusOK},
		{"blocks", `{"chat_id":42,"rich_message":{"blocks":[{"type":"paragraph","text":"hi"}]}}`, http.StatusOK},
		{"two sources", `{"chat_id":42,"rich_message":{"html":"<p>a</p>","markdown":"b"}}`, http.StatusBadRequest},
		{"empty rich_message", `{"chat_id":42,"rich_message":{}}`, http.StatusBadRequest},
		{"missing rich_message", `{"chat_id":42}`, http.StatusBadRequest},
		{"missing chat_id", `{"rich_message":{"html":"<p>a</p>"}}`, http.StatusBadRequest},
		{"malformed body", `{"chat_id":`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := New(Config{Quiet: true})
			rec := doRichTestPOST(t, srv, "/bot741:rich/sendRichMessage", tt.body)
			if rec.Code != tt.status {
				t.Fatalf("status=%d want %d body=%s", rec.Code, tt.status, rec.Body.String())
			}
		})
	}
}

func TestSendRichMessageResult(t *testing.T) {
	srv := New(Config{Quiet: true})
	rec := doRichTestPOST(t, srv, "/bot741:rich/sendRichMessage",
		`{"chat_id":42,"rich_message":{"blocks":[{"type":"paragraph","text":"hi"}],"is_rtl":true}}`)
	var env struct {
		Result struct {
			MessageID   int `json:"message_id"`
			RichMessage struct {
				Blocks []map[string]any `json:"blocks"`
				IsRTL  bool             `json:"is_rtl"`
			} `json:"rich_message"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Result.MessageID == 0 || len(env.Result.RichMessage.Blocks) != 1 || !env.Result.RichMessage.IsRTL {
		t.Fatalf("unexpected result %s", rec.Body.String())
	}

	rec = doRichTestPOST(t, srv, "/bot741:rich/sendRichMessage", `{"chat_id":42,"rich_message":{"html":"<p>hi</p>"}}`)
	if !strings.Contains(rec.Body.String(), `"rich_message":{"blocks":[]}`) {
		t.Fatalf("html input must return an empty block list, got %s", rec.Body.String())
	}
}

func TestRenderRichHTML(t *testing.T) {
	in := `<h2>Verbs</h2><p>Present <mark>tense</mark> x<sup>2</sup></p>
<table bordered striped><caption>Forms</caption><tr><th>Person</th><th colspan="2">Form</th></tr>
<tr><td align="center" valign="top" onclick="x()">ես</td><td colspan="0">եմ</td></tr></table>
<ul><li><input type="checkbox" checked>done</li></ul><ol start="3" type="a" reversed><li value="7">x</li></ol>
<details open><summary>More</summary>Hidden</details><hr/><img src="https://example.com/a.jpg"/>
<tg-button type="callback_data" data="x">Go</tg-button><script>alert(1)</script><a href="#note">ref</a>`
	got := string(renderRichMessage(&RichMessage{HTML: in}, "tok", 1, 7, "n"))
	for _, want := range []string{
		`<div class="rich">`, "<h2>Verbs</h2>", "<mark>tense</mark>", "<sup>2</sup>",
		`<div class="rich-table-wrap"><table class="rich-table bordered striped">`,
		"<caption>Forms</caption>", `<th colspan="2">Form</th>`, `<td align="center" valign="top">ես</td>`,
		"<td>եմ</td>", `<input type="checkbox" checked disabled>`, `<ol start="3" type="a" reversed>`,
		`<li value="7">`, "<details open><summary>More</summary>Hidden</details>", "<hr>",
		`<span class="media-tag">photo</span>`,
		`<button type="button" class="rich-button" hx-post="/debug/chat/tok/1/click"`,
		`>Go</button>`, `<a href="#note">ref</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, bad := range []string{"<script", "onclick", `colspan="0"`, "<br>"} {
		if strings.Contains(got, bad) {
			t.Errorf("unexpected %q in %s", bad, got)
		}
	}
}

func TestRenderRichBlocks(t *testing.T) {
	raw := `[
		{"type":"heading","size":9,"text":"Title"},
		{"type":"paragraph","text":["Hello ",{"type":"bold","text":"bold"}," ",{"type":"url","text":"link","url":"https://t.me"}," ",{"type":"url","text":"bad","url":"javascript:x"}]},
		{"type":"table","is_bordered":true,"is_compact":true,"caption":"Cap","cells":[
			[{"text":"H","is_header":true},{"text":"Wide","colspan":2,"align":"right"}],
			[{"text":"<b>raw</b>"},{"text":{"type":"spoiler","text":"s"}}]]},
		{"type":"list","items":[{"label":"1.","blocks":[{"type":"paragraph","text":"one"}]},{"label":"•","has_checkbox":true,"is_checked":true,"blocks":[]}]},
		{"type":"details","summary":"Sum","blocks":[{"type":"pre","text":"x := 1"}]},
		{"type":"photo","caption":{"text":"Pic"}}
	]`
	var blocks []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &blocks); err != nil {
		t.Fatal(err)
	}
	got := string(renderRichMessage(&RichMessage{Blocks: blocks}, "tok", 1, 7, "n"))
	for _, want := range []string{
		"<h6>Title</h6>", "<p>Hello <b>bold</b> ", `<a href="https://t.me" target="_blank" rel="noopener noreferrer">link</a>`,
		`<table class="rich-table bordered compact">`, "<caption>Cap</caption>", "<th>H</th>",
		`<td colspan="2" align="right">Wide</td>`, "<td>&lt;b&gt;raw&lt;/b&gt;</td>", `<span class="tg-spoiler">s</span>`,
		`<span class="rich-label">1.</span> <p>one</p>`, `<input type="checkbox" checked disabled>`,
		"<details><summary>Sum</summary><pre><code>x := 1</code></pre></details>",
		`<span class="media-tag">photo</span><figcaption>Pic</figcaption>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "javascript") {
		t.Errorf("unsafe url rendered: %s", got)
	}
}

func TestDebugChatShowsRichMessage(t *testing.T) {
	const token = "741:rich"
	srv := New(Config{Quiet: true})
	doRichTestPOST(t, srv, "/bot"+token+"/sendRichMessage",
		`{"chat_id":42,"rich_message":{"html":"<table><tr><td>cell</td></tr></table>"}}`)
	doRichTestPOST(t, srv, "/bot"+token+"/sendRichMessage",
		`{"chat_id":42,"rich_message":{"markdown":"**md** <b>x</b>"}}`)
	// parse_mode=HTML still rejects tables.
	doRichTestPOST(t, srv, "/bot"+token+"/sendMessage",
		`{"chat_id":42,"parse_mode":"HTML","text":"<table><tr><td>plain</td></tr></table>"}`)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
	body := rec.Body.String()
	if strings.Count(body, "<table") != 1 || !strings.Contains(body, "<td>cell</td>") {
		t.Fatalf("only the rich message may render a table:\n%s", body)
	}
	if !strings.Contains(body, "**md** &lt;b&gt;x&lt;") {
		t.Fatalf("markdown must render as escaped text:\n%s", body)
	}
}

func doRichTestMultipartPOST(t *testing.T, srv *Server, path string, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("WriteField(%s): %v", k, err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("Close multipart: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestEditMessageTextRichMessage(t *testing.T) {
	t.Run("blocks_html_markdown_clears_markup_and_preserves_position", func(t *testing.T) {
		const token = "741:editrich"
		srv := New(Config{Quiet: true})

		// Send initial plain message with inline keyboard.
		sendRec := doRichTestPOST(t, srv, "/bot"+token+"/sendMessage",
			`{"chat_id":42,"text":"original body","reply_markup":{"inline_keyboard":[[{"text":"Opt A","callback_data":"a"}]]}}`)
		if sendRec.Code != http.StatusOK {
			t.Fatalf("sendMessage status=%d body=%s", sendRec.Code, sendRec.Body.String())
		}
		var sent struct {
			Result struct {
				MessageID int `json:"message_id"`
			} `json:"result"`
		}
		if err := json.Unmarshal(sendRec.Body.Bytes(), &sent); err != nil {
			t.Fatal(err)
		}
		msgID := sent.Result.MessageID

		// Send a second message so we can verify position preservation.
		doRichTestPOST(t, srv, "/bot"+token+"/sendMessage", `{"chat_id":42,"text":"second message"}`)

		// 1. Edit with blocks via JSON, omitting reply_markup -> clears keyboard.
		editRec := doRichTestPOST(t, srv, "/bot"+token+"/editMessageText",
			fmt.Sprintf(`{"chat_id":42,"message_id":%d,"rich_message":{"blocks":[{"type":"paragraph","text":"edited blocks"}]}}`, msgID))
		if editRec.Code != http.StatusOK {
			t.Fatalf("edit blocks status=%d body=%s", editRec.Code, editRec.Body.String())
		}
		var editEnv struct {
			OK     bool `json:"ok"`
			Result struct {
				MessageID   int `json:"message_id"`
				RichMessage *struct {
					Blocks []map[string]any `json:"blocks"`
				} `json:"rich_message"`
			} `json:"result"`
		}
		if err := json.Unmarshal(editRec.Body.Bytes(), &editEnv); err != nil {
			t.Fatal(err)
		}
		if !editEnv.OK || editEnv.Result.RichMessage == nil || len(editEnv.Result.RichMessage.Blocks) != 1 {
			t.Fatalf("expected ok=true with rich_message blocks, got %s", editRec.Body.String())
		}

		msgRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
		body := msgRec.Body.String()
		if !strings.Contains(body, "<p>edited blocks</p>") {
			t.Fatalf("expected edited blocks body, got:\n%s", body)
		}
		if strings.Contains(body, "original body") {
			t.Fatalf("old body should be replaced:\n%s", body)
		}
		if strings.Contains(body, "Opt A") {
			t.Fatalf("omitted reply_markup must clear inline keyboard:\n%s", body)
		}
		if strings.Index(body, "<p>edited blocks</p>") > strings.Index(body, "second message") {
			t.Fatalf("edited message must keep its original position before second message:\n%s", body)
		}

		// 2. Edit with html via multipart JSON string.
		editRec = doRichTestMultipartPOST(t, srv, "/bot"+token+"/editMessageText", map[string]string{
			"chat_id":      "42",
			"message_id":   fmt.Sprintf("%d", msgID),
			"rich_message": `{"html":"<table><tr><td>edited html</td></tr></table>"}`,
		})
		if editRec.Code != http.StatusOK || !strings.Contains(editRec.Body.String(), `"rich_message":{"blocks":[]}`) {
			t.Fatalf("edit html multipart status=%d body=%s", editRec.Code, editRec.Body.String())
		}
		msgRec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
		body = msgRec.Body.String()
		if !strings.Contains(body, "<td>edited html</td>") || strings.Contains(body, "edited blocks") {
			t.Fatalf("expected html rich body in place of blocks:\n%s", body)
		}
		if strings.Index(body, "<td>edited html</td>") > strings.Index(body, "second message") {
			t.Fatalf("edited html message must keep original position:\n%s", body)
		}

		// 3. Edit with markdown via JSON.
		editRec = doRichTestPOST(t, srv, "/bot"+token+"/editMessageText",
			fmt.Sprintf(`{"chat_id":42,"message_id":%d,"rich_message":{"markdown":"**edited md**"}}`, msgID))
		if editRec.Code != http.StatusOK || !strings.Contains(editRec.Body.String(), `"rich_message"`) {
			t.Fatalf("edit markdown status=%d body=%s", editRec.Code, editRec.Body.String())
		}
		msgRec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
		body = msgRec.Body.String()
		if !strings.Contains(body, "**edited md**") || strings.Contains(body, "edited html") {
			t.Fatalf("expected markdown rich body in place of html:\n%s", body)
		}
	})

	t.Run("rich_to_rich_preserves_forum_topic", func(t *testing.T) {
		const token = "741:edittopic"
		srv := New(Config{Quiet: true})

		topicRec := doRichTestPOST(t, srv, "/bot"+token+"/createForumTopic", `{"chat_id":42,"name":"Theory"}`)
		if topicRec.Code != http.StatusOK {
			t.Fatalf("createForumTopic status=%d body=%s", topicRec.Code, topicRec.Body.String())
		}
		var topicEnv struct {
			Result struct {
				MessageThreadID int `json:"message_thread_id"`
			} `json:"result"`
		}
		if err := json.Unmarshal(topicRec.Body.Bytes(), &topicEnv); err != nil {
			t.Fatal(err)
		}
		threadID := topicEnv.Result.MessageThreadID

		sendRec := doRichTestPOST(t, srv, "/bot"+token+"/sendRichMessage",
			fmt.Sprintf(`{"chat_id":42,"message_thread_id":%d,"rich_message":{"html":"<p>old theory</p>"}}`, threadID))
		if sendRec.Code != http.StatusOK {
			t.Fatalf("sendRichMessage status=%d body=%s", sendRec.Code, sendRec.Body.String())
		}
		var sent struct {
			Result struct {
				MessageID int `json:"message_id"`
			} `json:"result"`
		}
		if err := json.Unmarshal(sendRec.Body.Bytes(), &sent); err != nil {
			t.Fatal(err)
		}

		editRec := doRichTestPOST(t, srv, "/bot"+token+"/editMessageText",
			fmt.Sprintf(`{"chat_id":42,"message_id":%d,"rich_message":{"html":"<p>new theory</p>"}}`, sent.Result.MessageID))
		if editRec.Code != http.StatusOK {
			t.Fatalf("editMessageText status=%d body=%s", editRec.Code, editRec.Body.String())
		}

		// Topic view shows the edited rich body.
		topicView := httptest.NewRecorder()
		srv.Handler().ServeHTTP(topicView, httptest.NewRequest(http.MethodGet,
			fmt.Sprintf("/debug/chat/%s/42/messages?thread=%d", token, threadID), nil))
		if !strings.Contains(topicView.Body.String(), "<p>new theory</p>") || strings.Contains(topicView.Body.String(), "old theory") {
			t.Fatalf("topic view must show edited rich body:\n%s", topicView.Body.String())
		}

		// General view must not contain the topic message.
		genView := httptest.NewRecorder()
		srv.Handler().ServeHTTP(genView, httptest.NewRequest(http.MethodGet,
			fmt.Sprintf("/debug/chat/%s/42/messages?thread=0", token), nil))
		if strings.Contains(genView.Body.String(), "new theory") {
			t.Fatalf("edited topic message leaked into General:\n%s", genView.Body.String())
		}
	})

	t.Run("plain_and_html_edit_unchanged", func(t *testing.T) {
		const token = "741:editplain"
		srv := New(Config{Quiet: true})

		sendRec := doRichTestPOST(t, srv, "/bot"+token+"/sendMessage", `{"chat_id":42,"text":"hello"}`)
		var sent struct {
			Result struct {
				MessageID int `json:"message_id"`
			} `json:"result"`
		}
		if err := json.Unmarshal(sendRec.Body.Bytes(), &sent); err != nil {
			t.Fatal(err)
		}

		// Plain edit without rich_message.
		editRec := doRichTestPOST(t, srv, "/bot"+token+"/editMessageText",
			fmt.Sprintf(`{"chat_id":42,"message_id":%d,"text":"plain updated"}`, sent.Result.MessageID))
		if editRec.Code != http.StatusOK || strings.Contains(editRec.Body.String(), `"rich_message"`) {
			t.Fatalf("plain edit status=%d body=%s", editRec.Code, editRec.Body.String())
		}
		msgRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
		if !strings.Contains(msgRec.Body.String(), "plain updated") {
			t.Fatalf("expected plain updated text:\n%s", msgRec.Body.String())
		}

		// parse_mode=HTML edit without rich_message.
		editRec = doRichTestPOST(t, srv, "/bot"+token+"/editMessageText",
			fmt.Sprintf(`{"chat_id":42,"message_id":%d,"parse_mode":"HTML","text":"<b>bold updated</b>"}`, sent.Result.MessageID))
		if editRec.Code != http.StatusOK {
			t.Fatalf("HTML edit status=%d body=%s", editRec.Code, editRec.Body.String())
		}
		msgRec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
		if !strings.Contains(msgRec.Body.String(), "<b>bold updated</b>") {
			t.Fatalf("expected HTML bold updated text:\n%s", msgRec.Body.String())
		}
	})
}

func TestEditMessageTextRichMessageValidation(t *testing.T) {
	tests := []struct {
		name      string
		multipart bool
		jsonBody  string
		fields    map[string]string
	}{
		{
			name:     "empty rich_message object",
			jsonBody: `{"chat_id":42,"message_id":1,"rich_message":{}}`,
		},
		{
			name:     "two sources html and markdown",
			jsonBody: `{"chat_id":42,"message_id":1,"rich_message":{"html":"<p>a</p>","markdown":"b"}}`,
		},
		{
			name:     "two sources blocks and html",
			jsonBody: `{"chat_id":42,"message_id":1,"rich_message":{"blocks":[{"type":"paragraph","text":"a"}],"html":"<p>b</p>"}}`,
		},
		{
			name:      "malformed json string multipart",
			multipart: true,
			fields:    map[string]string{"chat_id": "42", "message_id": "1", "rich_message": `{not-json`},
		},
		{
			name:      "empty string multipart",
			multipart: true,
			fields:    map[string]string{"chat_id": "42", "message_id": "1", "rich_message": ""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := New(Config{Quiet: true})
			var rec *httptest.ResponseRecorder
			if tt.multipart {
				rec = doRichTestMultipartPOST(t, srv, "/bot741:editval/editMessageText", tt.fields)
			} else {
				rec = doRichTestPOST(t, srv, "/bot741:editval/editMessageText", tt.jsonBody)
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d want 400 body=%s", rec.Code, rec.Body.String())
			}
			var env struct {
				OK bool `json:"ok"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.OK {
				t.Fatalf("expected ok=false, got %s", rec.Body.String())
			}
		})
	}
}

func TestAnswerCallbackQueryShowAlert(t *testing.T) {
	tests := []struct {
		name      string
		multipart bool
		jsonBody  string
		fields    map[string]string
		wantAlert bool
	}{
		{
			name:      "json bool true",
			jsonBody:  `{"callback_query_id":"cb1","text":"Notice!","show_alert":true}`,
			wantAlert: true,
		},
		{
			name:      "json bool false",
			jsonBody:  `{"callback_query_id":"cb1","text":"Notice!","show_alert":false}`,
			wantAlert: false,
		},
		{
			name:      "json omitted",
			jsonBody:  `{"callback_query_id":"cb1","text":"Notice!"}`,
			wantAlert: false,
		},
		{
			name:      "string true",
			multipart: true,
			fields:    map[string]string{"callback_query_id": "cb1", "text": "Notice!", "show_alert": "true"},
			wantAlert: true,
		},
		{
			name:      "string TRUE",
			multipart: true,
			fields:    map[string]string{"callback_query_id": "cb1", "text": "Notice!", "show_alert": "TRUE"},
			wantAlert: true,
		},
		{
			name:      "string 1",
			multipart: true,
			fields:    map[string]string{"callback_query_id": "cb1", "text": "Notice!", "show_alert": "1"},
			wantAlert: true,
		},
		{
			name:      "string false",
			multipart: true,
			fields:    map[string]string{"callback_query_id": "cb1", "text": "Notice!", "show_alert": "false"},
			wantAlert: false,
		},
		{
			name:      "string 0",
			multipart: true,
			fields:    map[string]string{"callback_query_id": "cb1", "text": "Notice!", "show_alert": "0"},
			wantAlert: false,
		},
		{
			name:      "string empty",
			multipart: true,
			fields:    map[string]string{"callback_query_id": "cb1", "text": "Notice!", "show_alert": ""},
			wantAlert: false,
		},
		{
			name:      "multipart omitted",
			multipart: true,
			fields:    map[string]string{"callback_query_id": "cb1", "text": "Notice!"},
			wantAlert: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const token = "741:alert"
			srv := New(Config{Quiet: true})
			srv.store.Bot(token).RegisterCallback("cb1", 42)

			var rec *httptest.ResponseRecorder
			if tt.multipart {
				rec = doRichTestMultipartPOST(t, srv, "/bot"+token+"/answerCallbackQuery", tt.fields)
			} else {
				rec = doRichTestPOST(t, srv, "/bot"+token+"/answerCallbackQuery", tt.jsonBody)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("answerCallbackQuery status=%d body=%s", rec.Code, rec.Body.String())
			}

			msgRec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
			body := msgRec.Body.String()
			hasAlert := strings.Contains(body, `id="alert"`)
			hasToast := strings.Contains(body, `id="toast"`)
			if tt.wantAlert {
				if !hasAlert || hasToast {
					t.Fatalf("expected #alert (not #toast), got:\n%s", body)
				}
			} else {
				if !hasToast || hasAlert {
					t.Fatalf("expected #toast (not #alert), got:\n%s", body)
				}
			}
			if !strings.Contains(body, "Notice!") {
				t.Fatalf("expected callback text in response, got:\n%s", body)
			}
		})
	}
}

func findHTMLNodes(root *nethtml.Node, match func(*nethtml.Node) bool) []*nethtml.Node {
	var out []*nethtml.Node
	var walk func(*nethtml.Node)
	walk = func(n *nethtml.Node) {
		if match(n) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func nodeText(n *nethtml.Node) string {
	var b strings.Builder
	var walk func(*nethtml.Node)
	walk = func(cur *nethtml.Node) {
		if cur.Type == nethtml.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func TestRenderRichClickableButtons(t *testing.T) {
	const token = "741:richbtn"
	const chatID = 42
	const userName = "alice"

	srv := New(Config{Quiet: true})

	// 1. Send rich blocks with clickable buttons (with styles) and a non-callback button.
	blockBody := `{"chat_id":42,"rich_message":{"blocks":[{"type":"paragraph","text":[` +
		`{"type":"button","button":{"text":"Tap word","callback_data":"word:42","style":"link"}},` +
		`" ",` +
		`{"type":"button","button":{"text":"Primary","callback_data":"act:ok","style":"primary"}},` +
		`" ",` +
		`{"type":"button","button":{"text":"Disabled"}}` +
		`]}]}}`
	sendBlockRec := doRichTestPOST(t, srv, "/bot"+token+"/sendRichMessage", blockBody)
	if sendBlockRec.Code != http.StatusOK {
		t.Fatalf("sendRichMessage blocks status=%d body=%s", sendBlockRec.Code, sendBlockRec.Body.String())
	}
	var blockSent struct {
		Result struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	if err := json.Unmarshal(sendBlockRec.Body.Bytes(), &blockSent); err != nil {
		t.Fatal(err)
	}

	// 2. Send rich HTML with clickable <tg-button> and non-callback <tg-button> variants.
	htmlBody := `{"chat_id":42,"rich_message":{"html":"<p>` +
		`<tg-button type=\"callback_data\" data=\"html:go\" style=\"success\">Go HTML</tg-button>` +
		`<tg-button type=\"url\" data=\"https://example.com\">Link Btn</tg-button>` +
		`<tg-button type=\"callback_data\" data=\"\">Empty Data</tg-button>` +
		`</p>"}}`
	sendHTMLRec := doRichTestPOST(t, srv, "/bot"+token+"/sendRichMessage", htmlBody)
	if sendHTMLRec.Code != http.StatusOK {
		t.Fatalf("sendRichMessage html status=%d body=%s", sendHTMLRec.Code, sendHTMLRec.Body.String())
	}
	var htmlSent struct {
		Result struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	if err := json.Unmarshal(sendHTMLRec.Body.Bytes(), &htmlSent); err != nil {
		t.Fatal(err)
	}

	// Fetch rendered debug chat messages.
	msgRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/debug/chat/%s/%d/messages?name=%s", token, chatID, userName), nil))
	if msgRec.Code != http.StatusOK {
		t.Fatalf("messages status=%d body=%s", msgRec.Code, msgRec.Body.String())
	}
	doc, err := nethtml.Parse(strings.NewReader(msgRec.Body.String()))
	if err != nil {
		t.Fatalf("parse messages html: %v", err)
	}

	// Check clickable <button class="rich-button..."> elements.
	buttons := findHTMLNodes(doc, func(n *nethtml.Node) bool {
		return n.Type == nethtml.ElementNode && n.Data == "button" && strings.Contains(attrValue(n, "class"), "rich-button")
	})
	wantButtons := []struct {
		label     string
		class     string
		data      string
		messageID int
	}{
		{"Tap word", "rich-button rich-button-link", "word:42", blockSent.Result.MessageID},
		{"Primary", "rich-button rich-button-primary", "act:ok", blockSent.Result.MessageID},
		{"Go HTML", "rich-button rich-button-success", "html:go", htmlSent.Result.MessageID},
	}
	if len(buttons) != len(wantButtons) {
		t.Fatalf("got %d clickable rich buttons, want %d; body:\n%s", len(buttons), len(wantButtons), msgRec.Body.String())
	}
	wantPost := fmt.Sprintf("/debug/chat/%s/%d/click", token, chatID)
	for i, want := range wantButtons {
		btn := buttons[i]
		if got := nodeText(btn); got != want.label {
			t.Errorf("button[%d] text=%q want %q", i, got, want.label)
		}
		if got := attrValue(btn, "type"); got != "button" {
			t.Errorf("button[%d] type=%q want button", i, got)
		}
		if got := attrValue(btn, "class"); got != want.class {
			t.Errorf("button[%d] class=%q want %q", i, got, want.class)
		}
		if got := attrValue(btn, "hx-post"); got != wantPost {
			t.Errorf("button[%d] hx-post=%q want %q", i, got, wantPost)
		}
		if got := attrValue(btn, "hx-swap"); got != "none" {
			t.Errorf("button[%d] hx-swap=%q want none", i, got)
		}
		if hasAttr(btn, "onclick") {
			t.Errorf("button[%d] must not carry inline onclick", i)
		}
		var vals struct {
			Data      string `json:"data"`
			MessageID int    `json:"message_id"`
			Name      string `json:"name"`
		}
		if err := json.Unmarshal([]byte(attrValue(btn, "hx-vals")), &vals); err != nil {
			t.Fatalf("button[%d] bad hx-vals %q: %v", i, attrValue(btn, "hx-vals"), err)
		}
		if vals.Data != want.data || vals.MessageID != want.messageID || vals.Name != userName {
			t.Errorf("button[%d] hx-vals=%+v want data=%q message_id=%d name=%q", i, vals, want.data, want.messageID, userName)
		}
	}

	// Check non-callback buttons render as <span class="rich-button"> without hx-post.
	spans := findHTMLNodes(doc, func(n *nethtml.Node) bool {
		return n.Type == nethtml.ElementNode && n.Data == "span" && strings.Contains(attrValue(n, "class"), "rich-button")
	})
	wantSpans := []string{"Disabled", "Link Btn", "Empty Data"}
	if len(spans) != len(wantSpans) {
		t.Fatalf("got %d non-callback rich-button spans, want %d; body:\n%s", len(spans), len(wantSpans), msgRec.Body.String())
	}
	for i, wantLabel := range wantSpans {
		if got := nodeText(spans[i]); got != wantLabel {
			t.Errorf("span[%d] text=%q want %q", i, got, wantLabel)
		}
		if hasAttr(spans[i], "hx-post") {
			t.Errorf("span[%d] (%q) must not have hx-post", i, wantLabel)
		}
	}

	// AC2.2: POSTing a clickable rich button's hx-post + hx-vals delivers callback_query with data and message_id.
	if rec := doRichTestPOST(t, srv, "/bot"+token+"/deleteWebhook", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("deleteWebhook status=%d body=%s", rec.Code, rec.Body.String())
	}
	clickBtn := buttons[0]
	var vals map[string]any
	if err := json.Unmarshal([]byte(attrValue(clickBtn, "hx-vals")), &vals); err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"data":       {fmt.Sprint(vals["data"])},
		"message_id": {fmt.Sprint(int(vals["message_id"].(float64)))},
		"name":       {fmt.Sprint(vals["name"])},
	}
	clickRec := httptest.NewRecorder()
	clickReq := httptest.NewRequest(http.MethodPost, attrValue(clickBtn, "hx-post"), strings.NewReader(form.Encode()))
	clickReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	srv.Handler().ServeHTTP(clickRec, clickReq)
	if clickRec.Code != http.StatusNoContent {
		t.Fatalf("click status=%d body=%s", clickRec.Code, clickRec.Body.String())
	}

	updRec := doRichTestPOST(t, srv, "/bot"+token+"/getUpdates", `{"timeout":0}`)
	if updRec.Code != http.StatusOK {
		t.Fatalf("getUpdates status=%d body=%s", updRec.Code, updRec.Body.String())
	}
	var updEnv struct {
		OK     bool     `json:"ok"`
		Result []Update `json:"result"`
	}
	if err := json.Unmarshal(updRec.Body.Bytes(), &updEnv); err != nil {
		t.Fatal(err)
	}
	if len(updEnv.Result) != 1 || updEnv.Result[0].CallbackQuery == nil {
		t.Fatalf("expected 1 callback_query update, got %s", updRec.Body.String())
	}
	cb := updEnv.Result[0].CallbackQuery
	if cb.Data != "word:42" || cb.Message == nil || cb.Message.MessageID != blockSent.Result.MessageID {
		t.Fatalf("callback_query=%+v want data=word:42 message_id=%d", cb, blockSent.Result.MessageID)
	}
}

func TestRenderRichParagraphNewlines(t *testing.T) {
	const token = "741:richnl"
	srv := New(Config{Quiet: true})

	// AC3.1: paragraph block with \n (plain string and nested bold) -> <br>; AC3.3: pre block keeps raw \n.
	doRichTestPOST(t, srv, "/bot"+token+"/sendRichMessage",
		`{"chat_id":42,"rich_message":{"blocks":[`+
			`{"type":"paragraph","text":"line 1\nline 2\nline 3"},`+
			`{"type":"paragraph","text":[{"type":"bold","text":"verse 1\nverse 2"}]},`+
			`{"type":"pre","text":"code 1\ncode 2"}`+
			`]}}`)

	// AC3.2: rich_message.html with literal \n inside <p> and between top-level blocks.
	doRichTestPOST(t, srv, "/bot"+token+"/sendRichMessage",
		`{"chat_id":42,"rich_message":{"html":"<p>html 1\nhtml 2</p>\n<p>next para</p>"}}`)

	msgRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(msgRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42/messages", nil))
	if msgRec.Code != http.StatusOK {
		t.Fatalf("messages status=%d body=%s", msgRec.Code, msgRec.Body.String())
	}
	body := msgRec.Body.String()

	if !strings.Contains(body, "<p>line 1<br>line 2<br>line 3</p>") {
		t.Errorf("paragraph block must convert \\n to <br>, got:\n%s", body)
	}
	if !strings.Contains(body, "<p><b>verse 1<br>verse 2</b></p>") {
		t.Errorf("nested inline text in paragraph block must convert \\n to <br>, got:\n%s", body)
	}
	if !strings.Contains(body, "<pre><code>code 1\ncode 2</code></pre>") {
		t.Errorf("pre block must preserve raw \\n without <br>, got:\n%s", body)
	}
	if !strings.Contains(body, "<p>html 1\nhtml 2</p>\n<p>next para</p>") {
		t.Errorf("rich HTML must not turn newlines between block tags into <br>, got:\n%s", body)
	}

	// AC3.2: chat.html CSS must give .rich p white-space: pre-wrap.
	pageRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pageRec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+token+"/42", nil))
	if pageRec.Code != http.StatusOK {
		t.Fatalf("chat page status=%d", pageRec.Code)
	}
	page := pageRec.Body.String()
	if !strings.Contains(page, ".rich p { margin: 0.25rem 0; white-space: pre-wrap; }") {
		t.Errorf("chat.html must set white-space: pre-wrap on .rich p")
	}
}
