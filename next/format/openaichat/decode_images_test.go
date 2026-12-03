package openaichat

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

var (
	testImagePNG  = base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01"))
	testImageJPEG = base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xff\xe0\x00\x10JFIF"))
	testImageSVG  = base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
)

func decodeStreamForTest(t *testing.T, chunks []string) ([]llm.Event, []llm.Loss) {
	t.Helper()
	d := NewStreamDecoder()
	var evs []llm.Event
	for _, ch := range chunks {
		e, err := d.Decode([]byte(ch))
		if err != nil {
			t.Fatalf("Decode(%s): %v", ch, err)
		}
		evs = append(evs, e...)
	}
	end, err := d.Close()
	if err != nil {
		t.Fatalf("Close: %v", err)
	}
	evs = append(evs, end...)
	var seq llm.Sequence
	for i, ev := range evs {
		if err := seq.Check(ev); err != nil {
			t.Fatalf("sequence check event[%d] (%s): %v", i, ev.Type, err)
		}
	}
	return evs, d.Losses()
}

func checkSequence(t *testing.T, evs []llm.Event) {
	t.Helper()
	var seq llm.Sequence
	for i, ev := range evs {
		if err := seq.Check(ev); err != nil {
			t.Fatalf("sequence check event[%d] (%s): %v", i, ev.Type, err)
		}
	}
}

func TestDecodeChatImagesSingleAfterText(t *testing.T) {
	pngURL := "data:image/png;base64," + testImagePNG
	upperURL := "DATA:IMAGE/PNG;BASE64," + testImagePNG

	for _, tc := range []struct {
		name string
		url  string
	}{
		{"lowercase", pngURL},
		{"uppercase", upperURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nonStream := fmt.Sprintf(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"Here it is.","images":[{"type":"image_url","index":0,"image_url":{"url":%q}}]},"finish_reason":"stop"}]}`, tc.url)
			stream := []string{
				`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"Here it is."},"finish_reason":null}]}`,
				fmt.Sprintf(`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"images":[{"type":"image_url","index":0,"image_url":{"url":%q}}]},"finish_reason":null}]}`, tc.url),
				`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				`[DONE]`,
			}

			for _, isStream := range []bool{false, true} {
				mode := "nonstream"
				if isStream {
					mode = "stream"
				}
				t.Run(mode, func(t *testing.T) {
					var evs []llm.Event
					var losses []llm.Loss
					if !isStream {
						var err error
						evs, losses, err = DecodeResponseLosses([]byte(nonStream))
						if err != nil {
							t.Fatalf("DecodeResponseLosses: %v", err)
						}
						checkSequence(t, evs)
					} else {
						evs, losses = decodeStreamForTest(t, stream)
					}
					if len(losses) != 0 {
						t.Fatalf("losses = %+v, want none", losses)
					}
					textIdx, mediaIdx := -1, -1
					mediaCount := 0
					for i, ev := range evs {
						if ev.Type == llm.EventTextDelta && ev.Delta == "Here it is." {
							textIdx = i
						}
						if ev.Type == llm.EventMedia {
							mediaCount++
							mediaIdx = i
							if ev.Media == nil || ev.Media.Kind != llm.MediaImage || ev.Media.MediaType != "image/png" || ev.Media.Data != testImagePNG {
								t.Fatalf("EventMedia = %+v, want png %q", ev.Media, testImagePNG)
							}
						}
					}
					if mediaCount != 1 {
						t.Fatalf("mediaCount = %d, want 1", mediaCount)
					}
					if textIdx < 0 || mediaIdx <= textIdx {
						t.Fatalf("textIdx=%d mediaIdx=%d, want media after text", textIdx, mediaIdx)
					}
				})
			}
		})
	}
}

func TestDecodeChatImagesTwo(t *testing.T) {
	pngURL := "data:image/png;base64," + testImagePNG
	jpegURL := "data:image/jpeg;base64," + testImageJPEG

	nonStream := fmt.Sprintf(`{"id":"chatcmpl-2","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"Two images","images":[{"type":"image_url","index":0,"image_url":{"url":%q}},{"type":"image_url","index":1,"image_url":{"url":%q}}]},"finish_reason":"stop"}]}`, pngURL, jpegURL)
	stream := []string{
		`{"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"Two images"},"finish_reason":null}]}`,
		fmt.Sprintf(`{"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"images":[{"type":"image_url","index":0,"image_url":{"url":%q}},{"type":"image_url","index":1,"image_url":{"url":%q}}]},"finish_reason":null}]}`, pngURL, jpegURL),
		`{"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	}

	for _, isStream := range []bool{false, true} {
		mode := "nonstream"
		if isStream {
			mode = "stream"
		}
		t.Run(mode, func(t *testing.T) {
			var evs []llm.Event
			var losses []llm.Loss
			if !isStream {
				var err error
				evs, losses, err = DecodeResponseLosses([]byte(nonStream))
				if err != nil {
					t.Fatalf("DecodeResponseLosses: %v", err)
				}
				checkSequence(t, evs)
			} else {
				evs, losses = decodeStreamForTest(t, stream)
			}
			if len(losses) != 0 {
				t.Fatalf("losses = %+v, want none", losses)
			}
			var got []*llm.OutputMedia
			for _, ev := range evs {
				if ev.Type == llm.EventMedia {
					got = append(got, ev.Media)
				}
			}
			if len(got) != 2 {
				t.Fatalf("got %d EventMedia, want 2", len(got))
			}
			if got[0].MediaType != "image/png" || got[0].Data != testImagePNG {
				t.Errorf("first image = %+v, want image/png", got[0])
			}
			if got[1].MediaType != "image/jpeg" || got[1].Data != testImageJPEG {
				t.Errorf("second image = %+v, want image/jpeg", got[1])
			}
		})
	}
}

func TestDecodeChatImagesInvalidDroppedWithLoss(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"https URL", "https://example.com/cat.png"},
		{"svg", "data:image/svg+xml;base64," + testImageSVG},
		{"bad base64", "data:image/png;base64,!!!not-base64!!!"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nonStream := fmt.Sprintf(`{"id":"chatcmpl-bad","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok","images":[{"type":"image_url","index":0,"image_url":{"url":%q}}]},"finish_reason":"stop"}]}`, tc.url)
			stream := []string{
				`{"id":"chatcmpl-bad","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`,
				fmt.Sprintf(`{"id":"chatcmpl-bad","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"images":[{"type":"image_url","index":0,"image_url":{"url":%q}}]},"finish_reason":null}]}`, tc.url),
				`{"id":"chatcmpl-bad","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				`[DONE]`,
			}

			for _, isStream := range []bool{false, true} {
				mode := "nonstream"
				wantPath := "choices[0].message.images"
				if isStream {
					mode = "stream"
					wantPath = "choices[0].delta.images"
				}
				t.Run(mode, func(t *testing.T) {
					var evs []llm.Event
					var losses []llm.Loss
					if !isStream {
						var err error
						evs, losses, err = DecodeResponseLosses([]byte(nonStream))
						if err != nil {
							t.Fatalf("DecodeResponseLosses: %v", err)
						}
						checkSequence(t, evs)
					} else {
						evs, losses = decodeStreamForTest(t, stream)
					}
					for _, ev := range evs {
						if ev.Type == llm.EventMedia {
							t.Fatalf("unexpected EventMedia emitted: %+v", ev.Media)
						}
					}
					if len(losses) != 1 {
						t.Fatalf("losses = %+v, want 1", losses)
					}
					if losses[0].Kind != llm.LossDropped || losses[0].Path != wantPath || losses[0].Detail == "" {
						t.Errorf("loss = %+v, want dropped on %q with detail", losses[0], wantPath)
					}
					if strings.Contains(losses[0].Detail, testImageSVG) || strings.Contains(losses[0].Detail, "!!!not-base64!!!") {
						t.Errorf("loss detail leaked media bytes: %+v", losses[0])
					}
				})
			}
		})
	}
}

func TestDecodeChatImagesCandidateChoice(t *testing.T) {
	pngURL := "data:image/png;base64," + testImagePNG
	nonStream := fmt.Sprintf(`{"id":"chatcmpl-cand","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"first"},"finish_reason":"stop"},{"index":1,"message":{"role":"assistant","content":"second","images":[{"type":"image_url","index":0,"image_url":{"url":%q}}]},"finish_reason":"stop"}]}`, pngURL)
	stream := []string{
		`{"id":"chatcmpl-cand","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"first"},"finish_reason":null},{"index":1,"delta":{"role":"assistant","content":"second"},"finish_reason":null}]}`,
		fmt.Sprintf(`{"id":"chatcmpl-cand","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":1,"delta":{"images":[{"type":"image_url","index":0,"image_url":{"url":%q}}]},"finish_reason":null}]}`, pngURL),
		`{"id":"chatcmpl-cand","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"},{"index":1,"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	}

	for _, isStream := range []bool{false, true} {
		mode := "nonstream"
		if isStream {
			mode = "stream"
		}
		t.Run(mode, func(t *testing.T) {
			var evs []llm.Event
			var losses []llm.Loss
			if !isStream {
				var err error
				evs, losses, err = DecodeResponseLosses([]byte(nonStream))
				if err != nil {
					t.Fatalf("DecodeResponseLosses: %v", err)
				}
				checkSequence(t, evs)
			} else {
				evs, losses = decodeStreamForTest(t, stream)
			}
			if len(losses) != 0 {
				t.Fatalf("losses = %+v, want none", losses)
			}
			found := 0
			for _, ev := range evs {
				if ev.Type == llm.EventMedia {
					t.Fatalf("unexpected top-level EventMedia for choice 1: %+v", ev.Media)
				}
				if ev.Type == llm.EventCandidate && ev.Candidate != nil && ev.Candidate.Kind == llm.CandidateMedia {
					found++
					c := ev.Candidate
					if c.Index != 1 || c.Media == nil || c.Media.Kind != llm.MediaImage || c.Media.MediaType != "image/png" || c.Media.Data != testImagePNG {
						t.Fatalf("candidate media = %+v, want index 1 png", c)
					}
				}
			}
			if found != 1 {
				t.Fatalf("found %d candidate media events, want 1", found)
			}
		})
	}
}

func TestDecodeChatImagesSizeLimits(t *testing.T) {
	t.Parallel()
	part25 := strings.Repeat("A", 25<<20)
	overURL := "data:image/png;base64," + part25
	nonStream := fmt.Sprintf(`{"id":"chatcmpl-big","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok","images":[{"type":"image_url","index":0,"image_url":{"url":%q}}]},"finish_reason":"stop"}]}`, overURL)
	evs, losses, err := DecodeResponseLosses([]byte(nonStream))
	if err != nil {
		t.Fatalf("DecodeResponseLosses oversize: %v", err)
	}
	for _, ev := range evs {
		if ev.Type == llm.EventMedia {
			t.Fatalf("oversize image should not emit EventMedia")
		}
	}
	if len(losses) != 1 || losses[0].Kind != llm.LossDropped || losses[0].Path != "choices[0].message.images" {
		t.Fatalf("oversize losses = %+v, want 1 dropped loss", losses)
	}

	part22 := strings.Repeat("A", 22<<20)
	partURL := "data:image/png;base64," + part22
	d := NewStreamDecoder()
	mediaCount := 0
	for i := range 5 {
		chunk := fmt.Sprintf(`{"id":"chatcmpl-cap","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"images":[{"type":"image_url","index":%d,"image_url":{"url":%q}}]},"finish_reason":null}]}`, i, partURL)
		ev, err := d.Decode([]byte(chunk))
		if err != nil {
			t.Fatalf("chunk %d decode: %v", i, err)
		}
		for _, e := range ev {
			if e.Type == llm.EventMedia {
				mediaCount++
			}
		}
	}
	if _, err := d.Decode([]byte(`{"id":"chatcmpl-cap","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)); err != nil {
		t.Fatalf("finish decode: %v", err)
	}
	if _, err := d.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if mediaCount != 4 {
		t.Fatalf("mediaCount = %d, want 4", mediaCount)
	}
	if len(d.Losses()) != 1 || d.Losses()[0].Path != "choices[0].delta.images" {
		t.Fatalf("reply-cap losses = %+v, want 1 on choices[0].delta.images", d.Losses())
	}
}

func TestDecodeChatImageKeepsCitationRangesOnTheWholeMessage(t *testing.T) {
	chunk := func(delta string) string {
		return `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":` + delta + `,"finish_reason":null}]}`
	}
	evs, losses := decodeStreamForTest(t, []string{
		chunk(`{"role":"assistant","content":"Paris "}`),
		chunk(`{"images":[{"type":"image_url","index":0,"image_url":{"url":"data:image/png;base64,` + testImagePNG + `"}}]}`),
		chunk(`{"content":"tower"}`),
		chunk(`{"annotations":[{"type":"url_citation","url_citation":{"url":"https://paris.example/","title":"P","start_index":0,"end_index":5}},{"type":"url_citation","url_citation":{"url":"https://tower.example/","title":"T","start_index":6,"end_index":11}}]}`),
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	})
	if len(losses) != 0 {
		t.Errorf("losses = %+v, want none", losses)
	}
	var text strings.Builder
	var cites []llm.Citation
	messages, media := 0, 0
	for _, ev := range evs {
		switch ev.Type {
		case llm.EventItemStart:
			if ev.Item.Kind == llm.ItemMessage {
				messages++
			}
		case llm.EventTextDelta:
			text.WriteString(ev.Delta)
		case llm.EventMedia:
			media++
		case llm.EventItemEnd:
			cites = append(cites, ev.Citations...)
		}
	}
	if messages != 1 || media != 1 || text.String() != "Paris tower" {
		t.Fatalf("messages=%d media=%d text=%q, want one message %q and one image", messages, media, text.String(), "Paris tower")
	}
	want := map[string][2]int{"https://paris.example/": {0, 5}, "https://tower.example/": {6, 11}}
	if len(cites) != len(want) {
		t.Fatalf("citations = %+v, want %d", cites, len(want))
	}
	for _, c := range cites {
		r, ok := want[c.URL]
		if !ok || c.StartIndex == nil || c.EndIndex == nil || *c.StartIndex != r[0] || *c.EndIndex != r[1] {
			t.Errorf("citation %s = %v..%v, want %v", c.URL, c.StartIndex, c.EndIndex, r)
		}
	}
}

func TestDecodeChatImageLeavesThinkTagsToTheText(t *testing.T) {
	chunk := func(index int, delta string) string {
		return fmt.Sprintf(`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":%d,"delta":%s,"finish_reason":null}]}`, index, delta)
	}
	image := `{"images":[{"type":"image_url","index":0,"image_url":{"url":"data:image/png;base64,` + testImagePNG + `"}}]}`
	for _, tc := range []struct {
		name   string
		chunks []string
	}{
		{"image before the think block", []string{chunk(0, `{"role":"assistant"}`), chunk(0, image), chunk(0, `{"content":"<think>secret</think>Hello"}`)}},
		{"image inside the think block", []string{chunk(0, `{"role":"assistant","content":"<think>sec"}`), chunk(0, image), chunk(0, `{"content":"ret</think>Hello"}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs, _ := decodeStreamForTest(t, append(tc.chunks, `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
			var reasoning, text strings.Builder
			media := 0
			for _, ev := range evs {
				switch ev.Type {
				case llm.EventReasoningDelta:
					reasoning.WriteString(ev.Delta)
				case llm.EventTextDelta:
					text.WriteString(ev.Delta)
				case llm.EventMedia:
					media++
				}
			}
			if reasoning.String() != "secret" || text.String() != "Hello" || media != 1 {
				t.Errorf("reasoning=%q text=%q media=%d, want secret, Hello and one image", reasoning.String(), text.String(), media)
			}
		})
	}
}
