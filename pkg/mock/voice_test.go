package mock

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

const voiceToken = "742:voice"

var testOgg = []byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00voice-bytes")

type voiceResp struct {
	OK          bool   `json:"ok"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
	Result      struct {
		MessageID       int    `json:"message_id"`
		MessageThreadID int    `json:"message_thread_id"`
		Caption         string `json:"caption"`
		Voice           *struct {
			FileID       string `json:"file_id"`
			FileUniqueID string `json:"file_unique_id"`
			Duration     int    `json:"duration"`
		} `json:"voice"`
	} `json:"result"`
}

// sendVoiceForm posts a multipart sendVoice. A non-nil upload is sent as the
// voice file part; otherwise fields["voice"] carries a file_id.
func sendVoiceForm(t *testing.T, srv *Server, upload []byte, fields map[string]string) (int, voiceResp) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("chat_id", "42")
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	if upload != nil {
		part, err := w.CreateFormFile("voice", "clip.ogg")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(upload)
	}
	_ = w.Close()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/bot"+voiceToken+"/sendVoice", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	srv.Handler().ServeHTTP(rec, req)
	var resp voiceResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("sendVoice response: %v: %s", err, rec.Body.String())
	}
	return rec.Code, resp
}

func uploadVoice(t *testing.T, srv *Server, fields map[string]string) voiceResp {
	t.Helper()
	code, resp := sendVoiceForm(t, srv, testOgg, fields)
	if code != http.StatusOK || !resp.OK {
		t.Fatalf("sendVoice upload status=%d resp=%+v", code, resp)
	}
	if resp.Result.Voice == nil || resp.Result.Voice.FileID == "" {
		t.Fatalf("sendVoice upload returned no voice file_id: %+v", resp)
	}
	return resp
}

func voiceChatHTML(t *testing.T, srv *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+voiceToken+"/42/messages", nil))
	return rec.Body.String()
}

var audioSrcRe = regexp.MustCompile(`<audio controls[^>]* src="(/debug/files/[^"]+)"`)

func TestSendVoiceUploadReturnsVoice(t *testing.T) {
	srv := New(Config{Quiet: true})
	resp := uploadVoice(t, srv, map[string]string{"caption": "hello", "duration": "2"})
	v := resp.Result.Voice
	if v.FileUniqueID == "" || v.Duration != 2 {
		t.Fatalf("voice = %+v, want file_unique_id and duration 2", *v)
	}
	if resp.Result.Caption != "hello" || resp.Result.MessageThreadID != 0 {
		t.Fatalf("result = %+v", resp.Result)
	}
	if f, ok := srv.Store().Files.Get(v.FileID); !ok || !bytes.Equal(f.Bytes, testOgg) {
		t.Fatalf("uploaded voice bytes were not stored under %q", v.FileID)
	}
}

func TestSendVoiceReusesKnownFileID(t *testing.T) {
	srv := New(Config{Quiet: true})
	id := uploadVoice(t, srv, nil).Result.Voice.FileID
	code, resp := sendVoiceForm(t, srv, nil, map[string]string{"voice": id, "caption": "again"})
	if code != http.StatusOK || resp.Result.Voice == nil || resp.Result.Voice.FileID != id {
		t.Fatalf("reuse status=%d resp=%+v", code, resp)
	}
	srcs := audioSrcRe.FindAllStringSubmatch(voiceChatHTML(t, srv), -1)
	if len(srcs) != 2 || srcs[0][1] != srcs[1][1] {
		t.Fatalf("want two players for the same upload, got %v", srcs)
	}
}

func TestSendVoiceRejectsUnknownFileID(t *testing.T) {
	srv := New(Config{Quiet: true})
	photoID := srv.Store().Files.Put("photo", "image/png", "p.png", []byte("png"))
	deleted := uploadVoice(t, srv, nil).Result.Voice.FileID
	srv.Store().Files.delete(deleted)
	before := len(srv.Store().Bot(voiceToken).Messages(42, 200))
	for _, ref := range []string{"AgACstale", photoID, deleted, "https://example.com/clip.ogg", ""} {
		code, resp := sendVoiceForm(t, srv, nil, map[string]string{"voice": ref})
		if code != http.StatusBadRequest || resp.OK || resp.ErrorCode != http.StatusBadRequest {
			t.Errorf("voice %q: status=%d resp=%+v, want 400", ref, code, resp)
		}
	}
	if after := len(srv.Store().Bot(voiceToken).Messages(42, 200)); after != before {
		t.Fatalf("rejected sends stored messages: before=%d after=%d", before, after)
	}
}

func TestSendVoiceRejectsFileIDFromEarlierRun(t *testing.T) {
	stale := uploadVoice(t, New(Config{Quiet: true}), nil).Result.Voice.FileID
	next := New(Config{Quiet: true})
	uploadVoice(t, next, nil)
	if code, resp := sendVoiceForm(t, next, nil, map[string]string{"voice": stale}); code != http.StatusBadRequest {
		t.Fatalf("stale id from an earlier run: status=%d resp=%+v, want 400", code, resp)
	}
}

func TestDebugChatPlaysUploadedVoice(t *testing.T) {
	srv := New(Config{Quiet: true})
	id := uploadVoice(t, srv, map[string]string{
		"caption":    "<b>card</b><blockquote expandable>credit</blockquote>",
		"parse_mode": "HTML",
	}).Result.Voice.FileID

	html := voiceChatHTML(t, srv)
	src := audioSrcRe.FindStringSubmatch(html)
	if src == nil || src[1] != "/debug/files/"+id {
		t.Fatalf("want an <audio controls> player for %s:\n%s", id, html)
	}
	if !strings.Contains(html, "<b>card</b>") || !strings.Contains(html, `<blockquote class="expandable">credit</blockquote>`) {
		t.Fatalf("caption was not rendered as HTML:\n%s", html)
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, src[1], nil))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), testOgg) {
		t.Fatalf("audio URL must serve the uploaded bytes, status=%d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/ogg" {
		t.Fatalf("Content-Type=%q, want audio/ogg", ct)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, src[1], nil)
	req.Header.Set("Range", "bytes=0-3")
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "OggS" {
		t.Fatalf("range request status=%d body=%q", rec.Code, rec.Body.String())
	}

	srv.Store().Files.delete(id)
	html = voiceChatHTML(t, srv)
	if audioSrcRe.MatchString(html) || !strings.Contains(html, `<span class="media-tag">voice</span>`) {
		t.Fatalf("released upload should fall back to a voice tag:\n%s", html)
	}
}
