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

var voiceControlRe = regexp.MustCompile(`(?s)<span class="msg-voice">.*?</audio></span>`)

func voiceControls(t *testing.T, html string, want int) []string {
	t.Helper()
	got := voiceControlRe.FindAllString(html, -1)
	if len(got) != want {
		t.Fatalf("want %d .msg-voice controls, got %d:\n%s", want, len(got), html)
	}
	return got
}

func assertVoiceControl(t *testing.T, control, fileID, duration string) {
	t.Helper()
	for _, part := range []string{
		`<button type="button" class="msg-voice-play"`,
		`<span class="msg-voice-wave"`,
		`<span class="msg-voice-duration">` + duration + `</span>`,
		`<audio hidden preload="metadata" src="/debug/files/` + fileID + `"></audio>`,
	} {
		if !strings.Contains(control, part) {
			t.Errorf("voice control lacks %s:\n%s", part, control)
		}
	}
}

func TestDebugChatDrawsVoiceControl(t *testing.T) {
	for _, tc := range []struct{ duration, want string }{
		{"2", "0:02"}, {"65", "1:05"}, {"600", "10:00"}, {"", "0:00"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			srv := New(Config{Quiet: true})
			fields := map[string]string{"caption": "card"}
			if tc.duration != "" {
				fields["duration"] = tc.duration
			}
			id := uploadVoice(t, srv, fields).Result.Voice.FileID
			html := voiceChatHTML(t, srv)
			control := voiceControls(t, html, 1)[0]
			assertVoiceControl(t, control, id, tc.want)
			if strings.Index(html, control) > strings.Index(html, "card") {
				t.Fatalf("voice control must sit above the caption:\n%s", html)
			}
		})
	}
}

func TestDebugChatPageStylesAndPlaysVoiceControl(t *testing.T) {
	srv := New(Config{Quiet: true})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/chat/"+voiceToken+"/42", nil))
	page := rec.Body.String()

	if !regexp.MustCompile(`\.msg-voice-play \{[^}]*border-radius: 50%`).MatchString(page) {
		t.Error("chat page lacks a round .msg-voice-play style")
	}
	if !strings.Contains(page, ".msg-voice-wave i") {
		t.Error("chat page lacks the CSS waveform")
	}
	script := regexp.MustCompile(`(?s)<script id="voice-control">(.*?)</script>`).FindStringSubmatch(page)
	if script == nil {
		t.Fatal("chat page lacks the voice control script")
	}
	for _, part := range []string{
		`document.getElementById('messages').addEventListener('click'`,
		`closest('.msg-voice-play')`,
		`closest('.msg-voice').querySelector('audio')`,
		`audio.play()`,
		`audio.pause()`,
	} {
		if !strings.Contains(script[1], part) {
			t.Errorf("voice control script lacks %s:\n%s", part, script[1])
		}
	}
}

type richVoiceResp struct {
	OK        bool `json:"ok"`
	ErrorCode int  `json:"error_code"`
	Result    struct {
		MessageID   int `json:"message_id"`
		RichMessage struct {
			Blocks []struct {
				Type      string `json:"type"`
				VoiceNote Voice  `json:"voice_note"`
			} `json:"blocks"`
		} `json:"rich_message"`
	} `json:"result"`
}

const richCardHTML = `<p>lemma</p><audio src="tg://audio?id=voice"></audio><p>glosses</p>`

func richMedia(id, kind, ref string, duration int) map[string]any {
	return map[string]any{"id": id, "media": map[string]any{"type": kind, "media": ref, "duration": duration}}
}

// sendRichVoice posts a multipart sendRichMessage with uploads as named file parts.
func sendRichVoice(t *testing.T, srv *Server, html string, uploads map[string][]byte, media ...map[string]any) (int, richVoiceResp) {
	t.Helper()
	rich, _ := json.Marshal(map[string]any{"html": html, "media": media})
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("chat_id", "42")
	_ = w.WriteField("rich_message", string(rich))
	for name, data := range uploads {
		part, err := w.CreateFormFile(name, name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(data)
	}
	_ = w.Close()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/bot"+voiceToken+"/sendRichMessage", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	srv.Handler().ServeHTTP(rec, req)
	var resp richVoiceResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("sendRichMessage response: %v: %s", err, rec.Body.String())
	}
	return rec.Code, resp
}

func returnedVoiceNote(t *testing.T, code int, resp richVoiceResp) Voice {
	t.Helper()
	blocks := resp.Result.RichMessage.Blocks
	if code != http.StatusOK || len(blocks) != 1 || blocks[0].Type != "voice_note" || blocks[0].VoiceNote.FileID == "" {
		t.Fatalf("status=%d resp=%+v, want one voice_note block", code, resp)
	}
	return blocks[0].VoiceNote
}

func TestSendRichMessageCapturesVoiceNoteUpload(t *testing.T) {
	srv := New(Config{Quiet: true})
	code, resp := sendRichVoice(t, srv, richCardHTML, map[string][]byte{"clip.ogg": testOgg},
		richMedia("voice", "voice_note", "attach://clip.ogg", 3))
	v := returnedVoiceNote(t, code, resp)
	if v.FileUniqueID == "" || v.Duration != 3 {
		t.Fatalf("voice_note = %+v, want file_unique_id and duration 3", v)
	}
	f, ok := srv.Store().Files.Get(v.FileID)
	if !ok || f.Kind != "voice" || !bytes.Equal(f.Bytes, testOgg) {
		t.Fatalf("attach:// upload was not stored as a voice file under %q", v.FileID)
	}
	if code, plain := sendVoiceForm(t, srv, nil, map[string]string{"voice": v.FileID}); code != http.StatusOK {
		t.Fatalf("sendVoice cannot reuse the rich voice file_id: status=%d resp=%+v", code, plain)
	}
}

func TestSendRichMessageReusesKnownVoiceFileID(t *testing.T) {
	srv := New(Config{Quiet: true})
	id := uploadVoice(t, srv, nil).Result.Voice.FileID
	code, resp := sendRichVoice(t, srv, richCardHTML, nil, richMedia("voice", "voice_note", id, 4))
	if v := returnedVoiceNote(t, code, resp); v.FileID != id || v.Duration != 4 {
		t.Fatalf("voice_note = %+v, want %s and duration 4", v, id)
	}
	controls := voiceControls(t, voiceChatHTML(t, srv), 2)
	assertVoiceControl(t, controls[1], id, "0:04")
}

func TestSendRichMessageRejectsUnknownVoiceFileID(t *testing.T) {
	srv := New(Config{Quiet: true})
	photoID := srv.Store().Files.Put("photo", "image/png", "p.png", []byte("png"))
	stale := uploadVoice(t, New(Config{Quiet: true}), nil).Result.Voice.FileID
	for _, ref := range []string{"AgACstale", stale, photoID, "https://example.com/clip.ogg", "attach://missing.ogg", ""} {
		code, resp := sendRichVoice(t, srv, richCardHTML, nil, richMedia("voice", "voice_note", ref, 1))
		if code != http.StatusBadRequest || resp.OK || resp.ErrorCode != http.StatusBadRequest {
			t.Errorf("voice_note %q: status=%d resp=%+v, want 400", ref, code, resp)
		}
	}
	if n := len(srv.Store().Bot(voiceToken).Messages(42, 200)); n != 0 {
		t.Fatalf("rejected sends stored %d messages", n)
	}
}

func TestDebugChatDrawsRichVoiceNoteInPlace(t *testing.T) {
	srv := New(Config{Quiet: true})
	body := richCardHTML + `<audio src="tg://audio?id=song"></audio><img src="tg://photo?id=pic">`
	code, resp := sendRichVoice(t, srv, body, map[string][]byte{"clip.ogg": testOgg},
		richMedia("voice", "voice_note", "attach://clip.ogg", 75),
		richMedia("song", "audio", "AgACsong", 9),
		richMedia("pic", "photo", "AgACpic", 0))
	id := returnedVoiceNote(t, code, resp).FileID

	html := voiceChatHTML(t, srv)
	control := voiceControls(t, html, 1)[0]
	assertVoiceControl(t, control, id, "1:15")
	if !strings.Contains(html, "<p>lemma</p>"+control+"<p>glosses</p>") {
		t.Fatalf("voice control is not where the <audio> was:\n%s", html)
	}
	for _, tag := range []string{"audio", "photo"} {
		if !strings.Contains(html, `<span class="media-tag">`+tag+`</span>`) {
			t.Errorf("other rich media lost its %s placeholder:\n%s", tag, html)
		}
	}

	srv.Store().Files.delete(id)
	html = voiceChatHTML(t, srv)
	voiceControls(t, html, 0)
	if !strings.Contains(html, `<p>lemma</p><span class="media-tag">audio</span><p>glosses</p>`) {
		t.Fatalf("released rich voice should fall back to the audio tag:\n%s", html)
	}
}
