package mock

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

// voiceWaveBars is the number of bars in the debug chat's voice waveform.
const voiceWaveBars = 24

// voiceControlHTML draws the debug chat's voice control for a stored voice
// upload. It returns "" once the mock no longer holds that upload.
func voiceControlHTML(files *FileStore, v Voice) template.HTML {
	if files == nil {
		return ""
	}
	if _, ok := files.Get(v.FileID); !ok {
		return ""
	}
	d := max(v.Duration, 0)
	return template.HTML(`<span class="msg-voice">` +
		`<button type="button" class="msg-voice-play" aria-label="Play or pause voice"></button>` +
		`<span class="msg-voice-wave" aria-hidden="true">` + strings.Repeat("<i></i>", voiceWaveBars) + `</span>` +
		fmt.Sprintf(`<span class="msg-voice-duration">%d:%02d</span>`, d/60, d%60) +
		`<audio hidden preload="metadata" src="/debug/files/` + html.EscapeString(url.PathEscape(v.FileID)) + `"></audio>` +
		`</span>`)
}

// uploadErrResp answers a failed upload capture.
func uploadErrResp(c *gin.Context, err error) {
	if errors.Is(err, errUploadTooLarge) || errors.Is(err, errFileStoreTooSmall) {
		errResp(c, http.StatusRequestEntityTooLarge, "Request Entity Too Large: "+err.Error())
		return
	}
	errResp(c, http.StatusBadRequest, "Bad Request: "+err.Error())
}

// knownVoice reports whether ref is an id this mock minted for a voice
// upload it still holds, and answers 400 otherwise. A voice row plays its
// stored upload, so no other reference can be reused.
func (h *Handlers) knownVoice(c *gin.Context, ref string) bool {
	if f, ok := h.Store.Files.Get(ref); !ok || f.Kind != "voice" {
		errResp(c, http.StatusBadRequest, "Bad Request: wrong file identifier/HTTP URL specified")
		return false
	}
	return true
}

type richVoiceNote struct {
	id    string // InputRichMessageMedia.id, referenced as tg://audio?id=<id>
	voice Voice
}

// captureRichVoiceNotes stores or looks up the voice_note entries of
// InputRichMessage.media. Other media kinds are left alone. It reports
// false after answering an error.
func (h *Handlers) captureRichVoiceNotes(c *gin.Context, raw json.RawMessage) ([]richVoiceNote, bool) {
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return nil, true
	}
	var notes []richVoiceNote
	for _, e := range entries {
		var entry struct {
			ID    any            `json:"id"`
			Media map[string]any `json:"media"`
		}
		if json.Unmarshal(e, &entry) != nil || toString(entry.Media["type"]) != "voice_note" {
			continue
		}
		ref := toString(entry.Media["media"])
		fileID := ""
		if part, ok := strings.CutPrefix(ref, "attach://"); ok {
			var err error
			if fileID, err = h.captureUploadAs(c, part, "voice"); err != nil {
				uploadErrResp(c, err)
				return nil, false
			}
		}
		if fileID == "" {
			if !h.knownVoice(c, ref) {
				return nil, false
			}
			fileID = ref
		}
		notes = append(notes, richVoiceNote{
			id:    toString(entry.ID),
			voice: Voice{FileID: fileID, FileUniqueID: fileID + "_u", Duration: toInt(entry.Media["duration"])},
		})
	}
	return notes, true
}

func (n richVoiceNote) block() json.RawMessage {
	b, _ := json.Marshal(struct {
		Type      string `json:"type"`
		VoiceNote Voice  `json:"voice_note"`
	}{"voice_note", n.voice})
	return b
}
