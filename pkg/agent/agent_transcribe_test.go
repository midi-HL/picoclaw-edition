package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/audio/asr"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// Regression guard: a successful transcription must NOT be written back into a
// `[voice: ...]` / `[audio: ...]` tag.
//
// Those tags mean "here is a FILE PATH you should transcribe". If the spoken
// text were placed inside them, the model would see `[voice: 今天天气不错]`,
// treat the Chinese text as a path, call transcribe_audio on it and fail —
// which is exactly the confusion this test prevents.
func TestTranscriptionOutputUsesDistinctMarker(t *testing.T) {
	const spoken = "今天天气不错我们出去走走吧"

	// Mirror the substitution performed by transcribeAudioInMessage.
	content := "[voice]"
	replaced := audioAnnotationRe.ReplaceAllStringFunc(content, func(string) string {
		return "[语音转写] " + spoken
	})

	if strings.Contains(replaced, "[voice:") || strings.Contains(replaced, "[audio:") {
		t.Fatalf("transcribed text must not be wrapped in a path tag, got %q", replaced)
	}
	if !strings.Contains(replaced, "[语音转写]") {
		t.Fatalf("expected the [语音转写] marker, got %q", replaced)
	}
	if !strings.Contains(replaced, spoken) {
		t.Fatalf("expected the spoken text to survive, got %q", replaced)
	}
}

// The annotation regex must still match the placeholder forms channels emit,
// including ones that already carry descriptive text.
func TestAudioAnnotationReMatchesPlaceholders(t *testing.T) {
	cases := []string{"[voice]", "[audio]", "[voice: voice message]", "[audio: file.ogg]"}
	for _, c := range cases {
		if !audioAnnotationRe.MatchString(c) {
			t.Fatalf("expected %q to match the annotation regex", c)
		}
	}
	// A transcribed marker must NOT be matched, otherwise re-processing would
	// rewrite already-transcribed text.
	if audioAnnotationRe.MatchString("[语音转写] 你好") {
		t.Fatal("[语音转写] must not be matched by the audio annotation regex")
	}
}

// A Telegram "audio" attachment (uploaded music/recording) must NOT be
// transcribed; only voice messages are. Without the source check every audio
// file the user shared was silently run through ASR.
func TestTranscribeAudioInMessage_SkipsTelegramAudioFiles(t *testing.T) {
	dir := t.TempDir()
	store := media.NewFileMediaStore()

	audioPath := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(audioPath, []byte("fake mp3"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref, err := store.Store(audioPath, media.MediaMeta{
		Filename:    "song.mp3",
		ContentType: "audio/mpeg",
		Source:      media.SourceTelegramAudio,
	}, "scope")
	if err != nil {
		t.Fatal(err)
	}

	al := &AgentLoop{mediaStore: store, transcriber: &countingTranscriber{}}
	msg := bus.InboundMessage{
		Content: "[audio]",
		Media:   []string{ref},
	}

	_, hadAudio := al.transcribeAudioInMessage(context.Background(), msg)
	if hadAudio {
		t.Fatal("audio file must not be treated as a voice message")
	}
	if c, ok := al.transcriber.(*countingTranscriber); ok && c.calls != 0 {
		t.Fatalf("transcriber must not be called for audio files, got %d calls", c.calls)
	}
}

type countingTranscriber struct {
	calls int
	err   error
	blank bool
}

func (c *countingTranscriber) Name() string { return "counting" }
func (c *countingTranscriber) Transcribe(_ context.Context, _ string) (*asr.TranscriptionResponse, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	if c.blank {
		return &asr.TranscriptionResponse{Text: " \t\n"}, nil
	}
	return &asr.TranscriptionResponse{Text: "x"}, nil
}

func TestTranscribeQuotedAudioThenVoice(t *testing.T) {
	store := media.NewFileMediaStore()
	dir := t.TempDir()
	register := func(name, source string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		ref, err := store.Store(path, media.MediaMeta{Filename: name, Source: source}, "scope")
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	song := register("song.mp3", media.SourceTelegramAudio)
	voice := register("voice.ogg", media.SourceTelegramVoice)
	al := &AgentLoop{mediaStore: store, cfg: &config.Config{}}
	music := bus.InboundMessage{Content: "[audio]", Media: []string{song}}
	if got, hadAudio := al.transcribeAudioInMessage(context.Background(), music); hadAudio || got.Content != music.Content {
		t.Errorf("unexpected ASR notice for a music file: %q", got.Content)
	}
	tr := &countingTranscriber{}
	al.transcriber = tr
	mixed := bus.InboundMessage{Content: "[quoted message]: [audio]\n[voice]", Media: []string{song, voice}}
	got, hadAudio := al.transcribeAudioInMessage(context.Background(), mixed)
	if !hadAudio || tr.calls != 1 || got.Content != "[quoted message]: [audio]\n[语音转写] x" || len(got.Media) != 1 || got.Media[0] != song {
		t.Fatalf("voice transcript attached to wrong media: %q %v, calls=%d", got.Content, got.Media, tr.calls)
	}
}

func TestTelegramQuotedVoiceAndAttachments(t *testing.T) {
	store := media.NewFileMediaStore()
	dir := t.TempDir()
	register := func(name, source, mime string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		ref, err := store.Store(path, media.MediaMeta{Filename: name, Source: source, ContentType: mime}, "scope")
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	voice := register("voice.ogg", media.SourceTelegramVoice, "audio/ogg")
	song := register("music.m4a", media.SourceTelegramAudio, "video/mp4")
	doc := register("recording.ogg", media.SourceTelegram, "audio/ogg")
	voiceTag := "[audio:" + filepath.Join(dir, "voice.ogg") + "]"
	songTag := "[audio:" + filepath.Join(dir, "music.m4a") + "]"
	docTag := "[file:" + filepath.Join(dir, "recording.ogg") + "]"
	for _, tc := range []struct {
		name            string
		transcriber     *countingTranscriber
		body, ref, want string
		failed          bool
	}{
		{"document", &countingTranscriber{}, "[file]", doc, docTag, false},
		{"failed_with_document", &countingTranscriber{err: errors.New("ASR offline")}, "[file]", doc, docTag, true},
		{"failed_with_music", &countingTranscriber{err: errors.New("ASR offline")}, "[audio]", song, songTag, true},
		{"blank_with_music", &countingTranscriber{blank: true}, "[audio]", song, songTag, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			al := &AgentLoop{mediaStore: store, cfg: &config.Config{}, transcriber: tc.transcriber}
			got, _ := al.transcribeAudioInMessage(context.Background(), bus.InboundMessage{
				Content: "quote [voice]\n\n" + tc.body, Media: []string{voice, tc.ref},
			})
			msg := resolveMediaRefs([]providers.Message{{Role: "user", Content: got.Content, Media: got.Media}}, store, 1024, 0)[0]
			quote, body, _ := strings.Cut(msg.Content, "\n\n")
			if len(msg.Media) != 0 || tc.transcriber.calls != 1 || body != tc.want {
				t.Fatalf("unexpected media or ASR calls: %q, inline=%d, calls=%d", msg.Content, len(msg.Media), tc.transcriber.calls)
			}
			if tc.failed {
				if !strings.HasPrefix(quote, "quote "+voiceTag+" ") || !strings.Contains(quote, "语音转写失败") {
					t.Fatalf("lost voice path or failure notice in quote: %q", quote)
				}
			} else if quote != "quote [语音转写] x" {
				t.Fatalf("unexpected quoted transcription: %q", quote)
			}
		})
	}
	al := &AgentLoop{mediaStore: store}
	if _, hadVoice := al.transcribeAudioInMessage(context.Background(), bus.InboundMessage{Content: "[file]", Media: []string{doc}}); hadVoice {
		t.Fatal("audio documents should not trigger a missing-ASR notice")
	}
}
