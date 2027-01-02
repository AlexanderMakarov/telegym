package mock

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Real Telegram changes only the keyboard on editMessageReplyMarkup, so the
// newest stored version must keep the content of the version before it.
func TestEditMessageReplyMarkupKeepsContent(t *testing.T) {
	const bot = "/bot741:markup"
	post := func(t *testing.T, srv *Server, method, body string) {
		t.Helper()
		if rec := doRichTestPOST(t, srv, bot+"/"+method, body); rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	edit := func(id int, fields string) string {
		return fmt.Sprintf(`{"chat_id":42,"message_id":%d,%s}`, id, fields)
	}
	const kb = `"reply_markup":{"inline_keyboard":[[{"text":"Go","callback_data":"go"}]]}`

	t.Run("text after an edit", func(t *testing.T) {
		srv := New(Config{Quiet: true})
		post(t, srv, "sendMessage", `{"chat_id":42,"text":"first",`+kb+`}`)
		b := srv.store.Bot("741:markup")
		id := b.Messages(42, 1)[0].MessageID
		post(t, srv, "editMessageText", edit(id, `"text":"<b>second</b>","parse_mode":"HTML",`+kb))
		post(t, srv, "editMessageReplyMarkup", edit(id, `"reply_markup":{"inline_keyboard":[]}`))

		got := b.Messages(42, 1)[0]
		if got.MessageID != id || got.Text != "<b>second</b>" || got.ParseMode != "HTML" {
			t.Fatalf("content changed: %+v", got)
		}
		if got.ReplyMarkup != nil && len(got.ReplyMarkup.InlineKeyboard) != 0 {
			t.Fatalf("keyboard kept: %+v", got.ReplyMarkup)
		}
	})

	t.Run("rich message in a topic", func(t *testing.T) {
		srv := New(Config{Quiet: true})
		post(t, srv, "sendRichMessage", `{"chat_id":42,"message_thread_id":7,"rich_message":{"html":"<p>hi</p>"}}`)
		b := srv.store.Bot("741:markup")
		sent := b.Messages(42, 1)[0]
		post(t, srv, "editMessageReplyMarkup", edit(sent.MessageID, kb))

		got := b.Messages(42, 1)[0]
		if got.RichMessage == nil || got.MessageThreadID != sent.MessageThreadID {
			t.Fatalf("content changed: %+v", got)
		}
		if got.ReplyMarkup == nil || len(got.ReplyMarkup.InlineKeyboard) != 1 {
			t.Fatalf("keyboard not set: %+v", got.ReplyMarkup)
		}
	})

	t.Run("not relayed by the proxy", func(t *testing.T) {
		relayed := make(chan string, 4)
		hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			var p proxyForwardPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			relayed <- p.Message.Text
		}))
		defer hook.Close()
		srv := New(Config{Quiet: true})
		srv.store.Proxy.Register("741:markup", hook.URL, []int64{42})
		post(t, srv, "sendMessage", `{"chat_id":42,"text":"once"}`)
		id := srv.store.Bot("741:markup").Messages(42, 1)[0].MessageID
		select {
		case <-relayed:
		case <-time.After(5 * time.Second):
			t.Fatal("sendMessage was not relayed")
		}
		post(t, srv, "editMessageReplyMarkup", edit(id, kb))
		select {
		case text := <-relayed:
			t.Fatalf("keyboard edit relayed as message %q", text)
		case <-time.After(200 * time.Millisecond):
		}
	})
}
