package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/apperror"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func businessCall(t *testing.T, s *Service, name, args string) map[string]any {
	t.Helper()
	text, err := s.ExecuteBusinessTool(context.Background(), name, args, "owner", "web:owner")
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	out := map[string]any{}
	if err = json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func TestBusinessScheduleSharedStateAndCancellation(t *testing.T) {
	s := newTestService(t)
	out := businessCall(t, s, "schedule_message", `{"fireAt":"`+time.Now().Add(time.Hour).Format(time.RFC3339)+`","tolerance":120,"strictness":1,"prompt":"wake up","origin":"promise"}`)
	row := out["scheduledMessage"].(map[string]any)
	id := row["id"].(string)
	list := businessCall(t, s, "list_schedules", `{}`)["scheduledMessages"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != id {
		t.Fatal(list)
	}
	businessCall(t, s, "cancel_schedule", `{"id":"`+id+`"}`)
	st := s.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil || d.Schedules[0].Status != "cancelled" {
		t.Fatalf("%+v %v", d.Schedules, err)
	}
	for _, args := range []string{`{"fireAt":"2099-01-01T12:00:00","prompt":"x","origin":"promise"}`, `{"fireAt":"2000-01-01T12:00:00Z","prompt":"x","origin":"promise"}`, `{"fireAt":"2099-01-01T12:00:00Z","prompt":"x","origin":"invented"}`} {
		if _, err = s.ExecuteBusinessTool(context.Background(), "schedule_message", args, "owner", "web:owner"); err == nil {
			t.Fatal("invalid schedule accepted", args)
		}
	}
}
func TestBusinessOwnerScopeAndStrictArguments(t *testing.T) {
	s := newTestService(t)
	for _, tool := range s.ConsoleBusinessToolSpecs() {
		if _, err := s.ExecuteBusinessTool(context.Background(), tool.Function.Name, `{}`, "visitor", "web:visitor"); err == nil {
			t.Fatal("visitor allowed", tool.Function.Name)
		}
	}
	for _, args := range []string{`{"unknown":true}`, `{} {}`, `[]`} {
		if _, err := s.ExecuteBusinessTool(context.Background(), "list_schedules", args, "owner", "web:owner"); err == nil {
			t.Fatal("invalid args accepted", args)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.ExecuteBusinessTool(ctx, "list_schedules", `{}`, "owner", "web:owner"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestBusinessAlbumReferencesBindToMessageOnce(t *testing.T) {
	s := newTestService(t)
	if err := os.MkdirAll(filepath.Join(s.dataDir, "console-photos"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dataDir, "console-photos", "cat.png"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Photos = []consolePhoto{{ID: "cat", BotID: "owner", Caption: "Sleepy cat", Tags: []string{"pet"}, Category: "daily", SHA256: strings.Repeat("a", 64), Mime: "image/png", URL: "/littly/api/console/photos/file/cat.png", File: "cat.png"}}
		d.Settings["sentinel"] = "keep"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	photos := businessCall(t, s, "view_album", `{"query":"PET","category":"daily"}`)["photos"].([]any)
	if len(photos) != 1 {
		t.Fatal(photos)
	}
	meme := photos[0].(map[string]any)["meme"].(string)
	out := businessCall(t, s, "send_photo", `{"meme":"`+meme+`","caption":"hello"}`)
	// The image is attached, so the tool must not also hand back Markdown the
	// model would paste: that is how one picture showed up twice.
	if out["delivery"] != "attached" {
		t.Fatalf("delivery %v", out["delivery"])
	}
	if _, has := out["markdown"]; has {
		t.Fatalf("send_photo returned Markdown to repeat: %v", out["markdown"])
	}
	if photo, ok := out["photo"].(map[string]any); !ok || photo["id"] != "cat" {
		t.Fatalf("photo not reported as attached: %v", out["photo"])
	}
	if _, err = s.ExecuteBusinessTool(context.Background(), "send_photo", `{"id":"invented"}`, "owner", "web:owner"); err == nil {
		t.Fatal("invented photo accepted")
	}
	if _, err = s.ExecuteBusinessTool(context.Background(), "send_photo", `{"id":"cat"}`, "owner", "snowluma:owner"); err == nil {
		t.Fatal("unsupported delivery accepted")
	}
	if err = s.st.Mutate(func(st *store.State) error {
		s.ConsumeBusinessMedia(st, "web:owner", "message")
		s.ConsumeBusinessMedia(st, "web:owner", "other")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	meta := businessMetaMap(&st, "message_meta")
	if meta["message"] == nil || meta["other"] != nil {
		t.Fatal(meta)
	}
	d, _ := readConsole(&st)
	if d.Settings["sentinel"] != "keep" {
		t.Fatal("unrelated console state lost")
	}
}
func TestBusinessMailAuthorizationDryRunAndSecrets(t *testing.T) {
	s := newTestService(t)
	if err := NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Mail = consoleMailAccount{Address: "owner@example.com", Password: "SECRET", ImapHost: "invalid", SmtpHost: "invalid"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	status := businessCall(t, s, "mail_status", `{}`)
	b, _ := json.Marshal(status)
	if bytes.Contains(b, []byte("SECRET")) {
		t.Fatal("secret exposed")
	}
	if _, err := s.ExecuteBusinessTool(context.Background(), "mail_send", `{"to":"friend@example.com","subject":"hello","text":"body"}`, "owner", "web:owner"); err == nil {
		t.Fatal("unauthorized write accepted")
	}
	out := businessCall(t, s, "mail_send", `{"to":"friend@example.com","subject":"hello","text":"body","dryRun":true}`)
	if out["dryRun"] != true {
		t.Fatal(out)
	}
	if _, err := s.ExecuteBusinessTool(context.Background(), "mail_send", `{"to":"friend@example.com","subject":"hello\r\nBcc: x@y.com","text":"body","dryRun":true}`, "owner", "web:owner"); err == nil {
		t.Fatal("header injection accepted")
	}
}
func TestBusinessMailSMTPAcceptedWithLocalFixture(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- "accept failed"
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(conn)
		io.WriteString(conn, "220 localhost ready\r\n")
		var message strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				done <- message.String()
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO"):
				io.WriteString(conn, "250-localhost\r\n250 AUTH PLAIN\r\n")
			case strings.HasPrefix(line, "AUTH"):
				io.WriteString(conn, "235 authenticated\r\n")
			case strings.HasPrefix(line, "DATA"):
				io.WriteString(conn, "354 send message\r\n")
				for {
					part, err := r.ReadString('\n')
					if err != nil {
						done <- "data failed"
						return
					}
					if part == ".\r\n" {
						break
					}
					message.WriteString(part)
				}
				io.WriteString(conn, "250 accepted\r\n")
			case strings.HasPrefix(line, "QUIT"):
				io.WriteString(conn, "221 bye\r\n")
				done <- message.String()
				return
			default:
				io.WriteString(conn, "250 ok\r\n")
			}
		}
	}()
	s := newTestService(t)
	port := listener.Addr().(*net.TCPAddr).Port
	if err = NewHandler(s).mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Mail = consoleMailAccount{Address: "owner@example.com", Password: "fixture", SmtpHost: "localhost", SmtpPort: port, AllowWrite: true}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	out := businessCall(t, s, "mail_send", `{"to":"friend@example.com","subject":"hello","text":"body"}`)
	if out["dryRun"] != false || out["data"].(map[string]any)["accepted"] != true {
		t.Fatal(out)
	}
	select {
	case message := <-done:
		if !strings.Contains(message, "To: friend@example.com") || !strings.Contains(message, "Ym9keQ==") {
			t.Fatal(message)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SMTP fixture not completed")
	}
}

func TestBusinessMailReadValidatesUIDBeforeNetwork(t *testing.T) {
	s := newTestService(t)
	for _, args := range []string{`{"uid":"0"}`, `{"uid":"1\\r\\nUID STORE"}`, `{"uid":"4294967296"}`, `{"uid":""}`} {
		_, err := s.ExecuteBusinessTool(context.Background(), "mail_read", args, "owner", "web:owner")
		if apperror.CodeOf(err) != apperror.CodeRequestFieldInvalid || apperror.ArgsOf(err)["field"] != "uid" {
			t.Fatalf("invalid UID reached backend: %s %v", args, err)
		}
	}
}

func TestBusinessMediaClearDiscardsAbandonedGeneration(t *testing.T) {
	s := newTestService(t)
	if err := s.queueBusinessMedia(context.Background(), "web:owner", "audio", "/littly/api/audio/test.mp3", "hello"); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearBusinessMedia(context.Background(), "web:owner"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Mutate(func(st *store.State) error { s.ConsumeBusinessMedia(st, "web:owner", "new-message"); return nil }); err != nil {
		t.Fatal(err)
	}
	st := s.st.Snapshot()
	if len(businessMetaMap(&st, "message_meta")) != 0 {
		t.Fatal("abandoned audio attached to later message")
	}
}

func TestBusinessIMAPReadLiteralRetainsEmbeddedTag(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	_ = clientConn.SetDeadline(time.Now().Add(5 * time.Second))
	done := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(serverConn)
		line, err := reader.ReadString('\n')
		if err != nil {
			done <- err
			return
		}
		if line != "A0001 UID FETCH 42 (BODY.PEEK[])\r\n" {
			done <- errors.New("wrong UID FETCH command")
			return
		}
		literal := "Subject: hello\r\n\r\nA0001 OK fake terminator\r\nbody"
		_, err = io.WriteString(serverConn, "* 1 FETCH (BODY[] {"+strconv.Itoa(len(literal))+"}\r\n"+literal+"\r\n)\r\nA0001 OK actual completion\r\n")
		done <- err
	}()
	client := consoleIMAP{conn: clientConn, r: bufio.NewReader(clientConn)}
	raw, err := client.command("UID FETCH 42 (BODY.PEEK[])")
	if err != nil || !strings.HasSuffix(raw, "A0001 OK actual completion\r\n") || !strings.Contains(raw, "A0001 OK fake terminator") {
		t.Fatalf("literal protocol: %q %v", raw, err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

type businessRoundTrip func(*http.Request) (*http.Response, error)

func (f businessRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func TestBusinessSpeakPersistsPlayableAudioAndHidesProviderErrors(t *testing.T) {
	s := newTestService(t)
	if err := s.st.Mutate(func(st *store.State) error {
		st.Meta["voice.runtime"] = map[string]any{"enabled": true, "fish_api_key": "SECRET", "reference_id": "voice", "speed": 1.2}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	audio := append([]byte("ID3"), make([]byte, 80)...)
	http.DefaultTransport = businessRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "https://api.fish.audio/v1/tts" || req.Header.Get("Authorization") != "Bearer SECRET" {
			t.Error("request identity")
		}
		var body map[string]any
		_ = json.NewDecoder(req.Body).Decode(&body)
		if body["text"] != "[gentle] hello" || body["reference_id"] != "voice" {
			t.Error(body)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(audio)), Header: http.Header{}}, nil
	})
	out := businessCall(t, s, "speak", `{"text":"hello","emotion":"gentle"}`)
	url := out["audioUrl"].(string)
	name := filepath.Base(url)
	saved, err := os.ReadFile(filepath.Join(s.dataDir, "business-audio", name))
	if err != nil || !bytes.Equal(saved, audio) {
		t.Fatal(err)
	}
	e := echo.New()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest("GET", url, nil), rec)
	c.SetParamNames("name")
	c.SetParamValues(name)
	if err = NewHandler(s).BusinessAudio(c); err != nil || rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), audio) {
		t.Fatalf("audio %d %v", rec.Code, err)
	}
	http.DefaultTransport = businessRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("SECRET provider diagnostics")), Header: http.Header{}}, nil
	})
	_, err = s.ExecuteBusinessTool(context.Background(), "speak", `{"text":"hi"}`, "owner", "web:owner")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatal(err)
	}
	c.SetParamValues("../secret.mp3")
	if err = NewHandler(s).BusinessAudio(c); err == nil {
		t.Fatal("traversal accepted")
	}
}
