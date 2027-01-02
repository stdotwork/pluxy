// Package llm is pluxy's internal model of a model request and its streamed reply.
//
// A request is an ordered list of typed items; a reply is a stream of events that open, fill and
// close output items and end in exactly one terminal event. The shapes follow the prompt and
// stream-part types of Vercel's AI SDK Language Model Specification and the items and streaming
// events of Open Responses. Client formats and provider extensions translate to and from this
// model; the extension protocol carries it on the wire.
package llm

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/stdotwork/pluxy/sdk/wirecase"
)

type Request struct {
	Model   string  `json:"model"`
	Stream  bool    `json:"stream"`
	Items   []Item  `json:"items"`
	Tools   []Tool  `json:"tools,omitempty"`
	Options Options `json:"options"`
	// Native is the client's original body, when core received one. An extension whose upstream
	// speaks Native.Format sends Native.Body unchanged instead of rebuilding it from Items.
	Native *Native `json:"native,omitempty"`
	// Origin holds the request's top-level fields that have no place in the model.
	Origin *Origin `json:"origin,omitempty"`
	// DropPolicy says what an extension does when building its upstream request would drop part
	// of this request: DropReport (the default) sends it and reports the losses, DropReject
	// refuses it with an unsupported error.
	DropPolicy string `json:"drop_policy,omitempty"`
	// Caller stands for the client key the request came with (protocol minor version 8): the
	// same for every request with that key to one extension, different for another key or
	// another extension, and not derivable from the key. Empty when the client sent no key. An
	// extension that keeps state from replies across requests keys it by Caller.
	Caller string `json:"caller,omitempty"`
	// StreamUsage is core's own record, never sent: a Chat client asked for a usage chunk at the
	// end of its stream (stream_options.include_usage), as its parser read from the body.
	StreamUsage bool `json:"-"`
	// MayMoveOn is core's own record, never sent: should this attempt time out before its reply
	// starts, routing has another account, pool member or fallback-chain step to move it to.
	MayMoveOn bool `json:"-"`
}

const (
	DropReport = "report"
	DropReject = "reject"
)

// Origin records where a request, item, part or tool came from: its format, its path in the
// source body (for example messages[2]) and, in Raw, its fields that have no place in the model,
// as one JSON object in Format. An encoder for Format writes Raw back; an encoder for another
// format reports each of them as dropped.
type Origin struct {
	Format string          `json:"format"`
	Path   string          `json:"path,omitempty"`
	Raw    json.RawMessage `json:"raw,omitempty"`
}

const (
	// LossApproximated: the meaning was carried over in a different form.
	LossApproximated = "approximated"
	// LossDropped: the target format has no place for it, so it was left out.
	LossDropped = "dropped"
)

// Loss is one thing a translation could not carry over exactly. Path names it in the source
// body (for example input[1].content[0] or metadata), or, where the translation edits the body it
// has built, in that built body (a Codex history repair names an input[N] of the built Responses
// body, and a Gemini thinking loss names a Gemini field, not one the client sent).
type Loss struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Detail string `json:"detail,omitempty"`
}

// MaxLosses is how many losses a translation lists in full.
const MaxLosses = 100

// AddLoss appends l to losses. One entry summarizes losses past MaxLosses.
// Its kind is LossDropped if any of the omitted losses was dropped.
func AddLoss(losses []Loss, l Loss) []Loss {
	switch {
	case len(losses) < MaxLosses:
		return append(losses, l)
	case len(losses) > MaxLosses:
		if l.Kind != LossDropped || losses[MaxLosses].Kind == LossDropped {
			return losses
		}
		losses = losses[:MaxLosses:MaxLosses]
	}
	return append(losses, Loss{Kind: l.Kind, Path: "...", Detail: "more losses not listed"})
}

// Translation reports how an upstream request was built from the client's request. When
// Passthrough is true the client's body went upstream rather than a body rebuilt from the model
// in format To; the extension may still have fitted it to its endpoint, and Losses then lists
// what that changed or dropped. Otherwise the body was rebuilt, and Losses lists what did not
// carry over. Everything not listed was preserved.
type Translation struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Passthrough bool   `json:"passthrough,omitempty"`
	Losses      []Loss `json:"losses,omitempty"`
}

func (t *Translation) Dropped() bool {
	if t == nil {
		return false
	}
	for _, l := range t.Losses {
		if l.Kind == LossDropped {
			return true
		}
	}
	return false
}

func (t *Translation) DroppedPaths() []string {
	if t == nil {
		return nil
	}
	var paths []string
	for _, l := range t.Losses {
		if l.Kind == LossDropped {
			paths = append(paths, l.Path)
		}
	}
	return paths
}

type Native struct {
	Format string          `json:"format"`
	Body   json.RawMessage `json:"body"`
	// Headers are the client's request headers that belong to Format and say how to read Body,
	// keyed by lower-case name: for Anthropic Messages, anthropic-version and anthropic-beta; for
	// OpenAI Responses, the Codex CLI's session and turn headers. An extension that passes Body
	// through sends those its upstream reads. For Anthropic Messages they also hold the headers
	// the client names itself with (anthropicmessages.ClientHeaders), which an extension may send
	// with a body it passes through.
	Headers map[string]string `json:"headers,omitempty"`
	// Parsed is core's own record, never sent: the body the request's Items, Tools and Origin
	// were parsed from, by Format's parser. While it is still Body (IsParsed), an extension that
	// parses Body gets the same Items, Tools and Origin, so core can leave them out of the call
	// (protocol minor version 27). Code that changes Body leaves Parsed alone, so the two differ
	// and core sends them, unless the change cannot change what the parser makes of them.
	Parsed json.RawMessage `json:"-"`
}

func (n *Native) IsParsed() bool {
	return n != nil && len(n.Body) > 0 && bytes.Equal(n.Parsed, n.Body)
}

const (
	FormatOpenAIChat        = "openai.chat"
	FormatOpenAIResponses   = "openai.responses"
	FormatAnthropicMessages = "anthropic.messages"
	// FormatGeminiGenerate is Gemini's GenerateContent API. Its model and whether it streams
	// are in the request path, not the body: Request.Model and Request.Stream carry them.
	FormatGeminiGenerate = "gemini.generate_content"
)

// Endpoint formats: the Native.Format of an endpoint call (protocol minor version 7), a client
// request to a provider endpoint beyond generation. The reply's body is the endpoint's own.
const (
	// FormatOpenAIResponsesCompact is OpenAI's Responses compaction, POST /v1/responses/compact:
	// a Responses request body, answered with one JSON object.
	FormatOpenAIResponsesCompact = "openai.responses.compact"
	// FormatCodexAlphaSearch is Codex's search endpoint, POST /v1/alpha/search: a search request
	// in Codex's own shape, which may name no model, answered with one JSON object.
	FormatCodexAlphaSearch = "codex.alpha_search"
	// FormatGeminiInteractions is Gemini's Interactions API, POST /v1beta/interactions: an
	// Interactions request in Google's own shape, which names a model or an agent; the reply is
	// one JSON object, or server-sent events when it asks for "stream": true.
	FormatGeminiInteractions = "gemini.interactions"
	// FormatGeminiEmbedContent is Gemini's single-content embedding endpoint,
	// POST /v1beta/models/{model}:embedContent: a Gemini EmbedContentRequest JSON body,
	// answered with one EmbedContentResponse JSON object (protocol minor 36).
	FormatGeminiEmbedContent = "gemini.embed_content"
	// FormatGeminiBatchEmbedContents is Gemini's batch embedding endpoint,
	// POST /v1beta/models/{model}:batchEmbedContents: a Gemini BatchEmbedContentsRequest JSON
	// body, answered with one BatchEmbedContentsResponse JSON object (protocol minor 36).
	FormatGeminiBatchEmbedContents = "gemini.batch_embed_contents"
	// FormatOpenAIResponsesInputTokens is OpenAI's Responses input token count, POST
	// /v1/responses/input_tokens: a Responses request body, answered with
	// {"object":"response.input_tokens","input_tokens":N}.
	FormatOpenAIResponsesInputTokens = "openai.responses.input_tokens"
	// FormatOpenAIImagesGenerations is OpenAI's Images API generation, POST
	// /v1/images/generations: a JSON body, answered with one JSON object, or server-sent events
	// when it asks for a stream.
	FormatOpenAIImagesGenerations = "openai.images.generations"
	// FormatOpenAIImagesEdits is OpenAI's Images API edit, POST /v1/images/edits, as for
	// generations. A multipart/form-data edit arrives in its JSON form: each field a member (n,
	// output_compression and partial_images as numbers, stream as a boolean, mask[file_id] and
	// mask[image_url] as mask.file_id and mask.image_url) and each file a data URL, the images
	// (image[] or image) appended to images[].image_url and the mask as mask.image_url.
	FormatOpenAIImagesEdits = "openai.images.edits"
	// FormatOpenAIAudioSpeech is OpenAI's speech endpoint, POST /v1/audio/speech: a JSON
	// request answered with binary audio under the upstream's Content-Type, or server-sent events
	// when it asks for "stream_format": "sse". The binary reply travels as base64 body pieces.
	FormatOpenAIAudioSpeech = "openai.audio.speech"
	// FormatOpenAIAudioTranscriptions is OpenAI's transcription endpoint, POST
	// /v1/audio/transcriptions. A multipart form arrives in its JSON form: each field a member,
	// the uploaded file as {filename, content_type, data} with data base64, and a repeated field
	// as a list. The reply is the upstream's, one JSON or text body or server-sent events.
	FormatOpenAIAudioTranscriptions = "openai.audio.transcriptions"
	// FormatOpenAIAudioTranslations is OpenAI's translation endpoint, POST
	// /v1/audio/translations, with the same request and reply form as transcriptions.
	FormatOpenAIAudioTranslations = "openai.audio.translations"
	// FormatOpenAIEmbeddings is OpenAI's Embeddings API, POST /v1/embeddings: a JSON body,
	// answered with one JSON object.
	FormatOpenAIEmbeddings = "openai.embeddings"
	// FormatGeminiREST is a call on one of the Gemini API's account-bound resources (cached
	// contents, files, batches, Interactions by id, operations). Its body is the envelope
	// GeminiREST that core builds from the client's request; the reply is Google's body, or for
	// an upload a GeminiUploadReply.
	FormatGeminiREST = "gemini.rest"
	// FormatXAIVideosGenerations is xAI's video generation, POST /v1/videos/generations: a JSON
	// body in xAI's shape, answered with one JSON object holding the job's request_id.
	FormatXAIVideosGenerations = "xai.videos.generations"
	// FormatXAIVideosEdits is a video edit, POST /v1/videos/edits, in xAI's shape or an
	// OpenAI-compatible host's: a JSON body, answered with the upstream's JSON object, which
	// holds the job's request_id (xAI) or id.
	FormatXAIVideosEdits = "xai.videos.edits"
	// FormatXAIVideosExtensions is a video extension, POST /v1/videos/extensions, as for edits.
	FormatXAIVideosExtensions = "xai.videos.extensions"
	// FormatXAIVideosRetrieve is a video job's result, GET /v1/videos/{request_id}: a body core
	// builds, {"request_id": "..."}, answered with the upstream's JSON status object. An account
	// the job is not on answers a retryable, credential-scoped unsupported error with status 404.
	FormatXAIVideosRetrieve = "xai.videos.retrieve"
	// FormatOpenAIREST is a call on one of OpenAI's account-bound resources (files, uploads,
	// batches, stored responses, videos): an OpenAIREST body core builds from the client's
	// request, answered with the upstream's reply as it came, with its content type. A binary
	// reply's pieces are base64 (EndpointBodyIsBase64). An account the call's resource is not on,
	// or whose host does not offer the resource, answers a retryable, credential-scoped
	// unsupported error with the upstream's status (404 or 405).
	FormatOpenAIREST = "openai.rest"
	// FormatAnthropicREST is a call on one of Anthropic's account-bound resources (files and
	// message batches): as FormatOpenAIREST, with an OpenAIREST body. When every request of a new
	// batch names one model, the call's model is the account's name for it.
	FormatAnthropicREST = "anthropic.rest"
)

// OpenAIREST is the body of an openai.rest or anthropic.rest call: the client's request on one of
// the API's account-bound resources, to send to the account's base URL.
type OpenAIREST struct {
	// Method is the client's HTTP method: GET, POST or DELETE.
	Method string `json:"method"`
	// Path follows the API's /v1/, with no leading slash and no . or .. segment; each id in it
	// is escaped as one path segment.
	Path string `json:"path"`
	// Query is the client's raw query string, without the "?".
	Query string `json:"query,omitempty"`
	// Body is the client's JSON body, or null when it sent none or sent Raw.
	Body json.RawMessage `json:"body"`
	// Raw is a body that is not JSON, such as a multipart upload, as the client sent it.
	Raw *OpenAIRESTRaw `json:"raw,omitempty"`
}

// OpenAIRESTRaw is a request body that is not JSON: its Content-Type, and its bytes in base64.
type OpenAIRESTRaw struct {
	ContentType string `json:"content_type"`
	Data        string `json:"data"`
}

// EndpointBodyIsBase64 reports whether the body pieces of an endpoint reply of this format and
// content type are base64 of the body's bytes rather than its text: openai.audio.speech's audio,
// and an openai.rest, anthropic.rest or gemini.rest reply that is neither JSON nor text.
func EndpointBodyIsBase64(format, contentType string) bool {
	switch format {
	case FormatOpenAIAudioSpeech:
		return !wirecase.IsEventStream(contentType)
	case FormatOpenAIREST, FormatAnthropicREST, FormatGeminiREST:
		return !wirecase.IsJSON(contentType) && !wirecase.HasTopType(contentType, "text")
	}
	return false
}

// GeminiREST is the body of a FormatGeminiREST call: the client's method, API version, the path
// after the version (cachedContents/abc, batches/xyz:cancel), its query without the key, and its
// JSON body, or null. Upload is set for a request to Google's upload path.
type GeminiREST struct {
	Method  string            `json:"method"`
	Version string            `json:"version"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query,omitempty"`
	Body    json.RawMessage   `json:"body"`
	Upload  *GeminiUpload     `json:"upload,omitempty"`
}

// GeminiUpload is an upload's part of a GeminiREST call. URL is Google's resumable upload URL a
// chunk goes to, empty for the request that starts an upload or a multipart upload; Data is the
// request's raw bytes, base64. The X-Goog-Upload-* and Content-Type headers travel in the
// call's native headers.
type GeminiUpload struct {
	URL  string `json:"url,omitempty"`
	Data string `json:"data,omitempty"`
}

// GeminiUploadReply is the reply body of an upload call: Google's X-Goog-Upload-Status,
// X-Goog-Upload-URL, X-Goog-Upload-Size-Received and X-Goog-Upload-Chunk-Granularity headers and
// its JSON body, or null.
type GeminiUploadReply struct {
	Status           string          `json:"status,omitempty"`
	URL              string          `json:"url,omitempty"`
	SizeReceived     string          `json:"size_received,omitempty"`
	ChunkGranularity string          `json:"chunk_granularity,omitempty"`
	Body             json.RawMessage `json:"body"`
}

// EndpointReply is the Raw of an endpoint call's response.start: how to send the reply's body,
// which follows in native events, each a JSON string holding the next piece of the body.
type EndpointReply struct {
	ContentType string `json:"content_type"`
	// Status is the reply's HTTP status: 200, 201, 202 or 204, or 0 for 200.
	Status int `json:"status,omitempty"`
	// Headers are response headers by lower-case name; core sends only content-disposition.
	Headers map[string]string `json:"headers,omitempty"`
}

// EndpointReplyStatusOK reports whether core passes on status as an endpoint reply's status.
func EndpointReplyStatusOK(status int) bool {
	switch status {
	case 0, 200, 201, 202, 204:
		return true
	}
	return false
}

const (
	ItemTypeMessage    = "message"
	ItemTypeToolCall   = "tool_call"
	ItemTypeToolResult = "tool_result"
	ItemTypeReasoning  = "reasoning"
	// ItemTypeNative is an item core could not interpret; Origin.Raw holds it whole.
	ItemTypeNative = "native"
)

const (
	RoleSystem    = "system"
	RoleDeveloper = "developer"
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

type Item struct {
	Type string `json:"type"`
	// ID is the item's own identifier in its source format, when it had one (Responses item
	// ids). It names the item; it is not content.
	ID string `json:"id,omitempty"`

	Role string `json:"role,omitempty"`
	// Content is a message's parts. On a tool_result (protocol minor 25) it is the result's parts
	// when the result holds more than text: images, files or parts core could not interpret, in
	// the order the client gave them. Output then still holds the result's text parts joined, for
	// an encoder or extension that can send only text.
	Content []Part `json:"content,omitempty"`
	// TextContent is true when the source gave the content as a plain string rather than a list
	// of parts; an encoder that has both forms keeps the source's.
	TextContent bool `json:"text_content,omitempty"`

	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// Custom marks a call to a custom (freeform) tool: Arguments is the tool's raw input, not
	// JSON.
	Custom bool   `json:"custom,omitempty"`
	Output string `json:"output,omitempty"`
	// IsError marks a tool result that reports the tool failed (protocol minor 25).
	IsError bool `json:"is_error,omitempty"`
	// reasoning: the reasoning text or summary the client replayed. Opaque reasoning data, such
	// as an encrypted blob, stays in Origin.Raw.
	Text string `json:"text,omitempty"`

	Origin *Origin `json:"origin,omitempty"`
}

const (
	PartText   = "text"
	PartImage  = "image"
	PartFile   = "file"
	PartNative = "native"
)

type Part struct {
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	URL    string `json:"url,omitempty"`
	Detail string `json:"detail,omitempty"`
	// file: one of FileID (a file stored with the provider), FileData (inline, as a data: URL
	// or base64) or URL.
	FileID   string `json:"file_id,omitempty"`
	FileData string `json:"file_data,omitempty"`
	Filename string `json:"filename,omitempty"`
	// native: a part core could not interpret, kept as the client sent it.
	Format string          `json:"format,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`

	Origin *Origin `json:"origin,omitempty"`
}

const (
	ToolFunction = "function"
	// ToolWebSearch is a provider-hosted web search tool (protocol minor version 29). WebSearch
	// holds the settings more than one format can say; Origin holds the client's original tool.
	ToolWebSearch = "web_search"
	// ToolCodeExecution is a provider-hosted code execution tool (protocol minor version 30).
	// Origin holds the client's original tool.
	ToolCodeExecution = "code_execution"
	// ToolNative is a tool core could not interpret, such as a provider-hosted tool;
	// Origin.Raw holds it whole.
	ToolNative = "native"
)

// An empty Type means function.
type Tool struct {
	Type        string          `json:"type,omitempty"`
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	// Strict asks the provider to make arguments follow Parameters exactly.
	Strict    *bool          `json:"strict,omitempty"`
	WebSearch *WebSearchTool `json:"web_search,omitempty"`
	Origin    *Origin        `json:"origin,omitempty"`
}

func (t Tool) IsFunction() bool {
	return t.Type == "" || t.Type == ToolFunction
}

// Nil or empty means not set.
type Options struct {
	MaxOutputTokens   *int            `json:"max_output_tokens,omitempty"`
	Temperature       *float64        `json:"temperature,omitempty"`
	TopP              *float64        `json:"top_p,omitempty"`
	Stop              []string        `json:"stop,omitempty"`
	ToolChoice        *ToolChoice     `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls,omitempty"`
	ResponseFormat    *ResponseFormat `json:"response_format,omitempty"`
	ReasoningEffort   string          `json:"reasoning_effort,omitempty"`
	// ThinkingSuffix is the thinking setting the client wrote after the model name, as in
	// gpt-5(high): a level, none or auto, or a token budget (see SplitThinkingSuffix). Core has
	// taken it off Model and off the model in Native.Body. It wins over ReasoningEffort and over
	// any reasoning or thinking settings in Native.Body, also in a body sent unchanged.
	ThinkingSuffix string `json:"thinking_suffix,omitempty"`
	// ServiceTier is the service tier the client asked for (protocol minor version 28): auto,
	// default, flex, priority, scale or ultrafast (the ServiceTier constants), or another value
	// the client named, as it wrote it. A format that names a tier otherwise is read into these
	// (Messages' standard_only is default, its speed fast and Gemini's priority are priority,
	// Gemini's standard is default); an OpenAI format's fast stays fast, and
	// CanonicalServiceTier makes it priority. Empty: the client named none, and the upstream's
	// own default applies. A paid tier is sent only when the client asked for it or its
	// equivalent; a tier a format cannot say is dropped with a loss, never moved to another.
	ServiceTier string `json:"service_tier,omitempty"`
	// Verbosity is how long an answer the client asked for (protocol minor version 28): low,
	// medium or high, or another value it named, as it wrote it. Empty: the client named none.
	// Chat Completions and Responses have it; another format drops it with a loss.
	Verbosity string `json:"verbosity,omitempty"`
	// CandidateCount is how many candidate replies the client asked for (protocol minor version
	// 35): Chat Completions n or Gemini generationConfig.candidateCount. Zero or 1 means a single
	// candidate and sends no field on translation.
	CandidateCount int `json:"candidate_count,omitempty"`
	// TopK is the number of most likely tokens the client asked to sample from (protocol minor
	// version 69): Gemini generationConfig.topK, as a whole number of 1 or more. Nil means the
	// client named none. An upstream whose own API documents top_k takes it as that field.
	TopK *int `json:"top_k,omitempty"`
	// ResponseModalities are the kinds of output the client asked for (protocol minor version
	// 69): Gemini generationConfig.responseModalities, as the client wrote them (TEXT, IMAGE or
	// AUDIO in Google's spelling). Empty means the client named none. An upstream whose own API
	// documents modalities takes the ones it lists, in its own spelling.
	ResponseModalities []string `json:"response_modalities,omitempty"`
}

const (
	ToolChoiceAuto     = "auto"
	ToolChoiceNone     = "none"
	ToolChoiceRequired = "required"
	ToolChoiceTool     = "tool"
	// ToolChoiceCodeExecution forces the provider-hosted code execution tool (protocol minor
	// version 30).
	ToolChoiceCodeExecution = "code_execution"
)

type ToolChoice struct {
	Mode string `json:"mode"`
	Name string `json:"name,omitempty"`
	// Allowed is the set of tools the model may choose from, when the client named a set instead
	// of one tool (OpenAI's allowed_tools, Gemini's allowedFunctionNames). Mode is then auto or
	// required, and Name is empty. A format that has no allowed list carries the narrowing by
	// defining only these tools. An extension below protocol minor 0.26 cannot read it: core
	// sends the choice without the list and cuts the request's tools to the function tools it
	// names, and refuses the request as invalid when it names none of them.
	Allowed []string `json:"allowed,omitempty"`
}

const (
	ResponseFormatText       = "text"
	ResponseFormatJSONObject = "json_object"
	ResponseFormatJSONSchema = "json_schema"
)

type ResponseFormat struct {
	Type        string          `json:"type"`
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
}

const (
	EventResponseStart  = "response.start"
	EventItemStart      = "item.start"
	EventTextDelta      = "text.delta"
	EventReasoningDelta = "reasoning.delta"
	EventToolInputDelta = "tool_input.delta"
	EventItemEnd        = "item.end"
	EventMedia          = "media"
	EventCandidate      = "candidate"
	EventNative         = "native"
	EventFinish         = "finish"
	EventError          = "error"
	// EventRawPart carries, in Delta, the next piece of the raw of the next event that is not a
	// raw.part (protocol minor version 49). Core joins the pieces into that event's raw as it reads
	// them, so no reader of core's events sees one.
	EventRawPart = "raw.part"
)

type Event struct {
	Type string `json:"type"`

	Index int    `json:"index"`
	Delta string `json:"delta,omitempty"`

	Response *ResponseInfo `json:"response,omitempty"`
	Item     *ItemStart    `json:"item,omitempty"`
	// Opaque, on the item.end of a reasoning item, is the provider's opaque record of that
	// reasoning, which the provider needs back to continue from it (an Anthropic thinking
	// signature, a Responses reasoning item's encrypted_content). A client format with a place
	// for it (a Responses reasoning item's encrypted_content, a thinking block's signature)
	// carries it.
	Opaque *Opaque `json:"opaque,omitempty"`
	// Citations, on the item.end of a message item (protocol minor version 31), are the web
	// citations attached to that message item's text.
	Citations Citations `json:"citations,omitempty"`
	Finish    *Finish   `json:"finish,omitempty"`
	Usage     *Usage    `json:"usage,omitempty"`
	// Sources, on finish (protocol minor version 31), are the web sources returned by the
	// upstream's hosted web searches in this reply.
	Sources Sources `json:"sources,omitempty"`
	// SearchQueries, on finish (protocol minor version 48), are the queries the upstream's hosted
	// web searches ran in this reply, in order, without repeats.
	SearchQueries []string `json:"search_queries,omitempty"`
	// CodeExecutions, on finish (protocol minor version 32), are the server-side code
	// execution runs completed during this reply.
	CodeExecutions CodeExecutions `json:"code_executions,omitempty"`
	// Media, on a media event (protocol minor version 33), is one image or audio part
	// generated by the model.
	Media *OutputMedia `json:"media,omitempty"`
	// Candidate, on a candidate event (protocol minor version 35), is one step of a candidate
	// reply after candidate 0 (index >= 1).
	Candidate *CandidateEvent `json:"candidate,omitempty"`
	Error     *Error          `json:"error,omitempty"`
	// AccountQuota, on response.start, finish or error (protocol minor version 51), is the serving
	// account's quota as this reply showed it, such as from the upstream's rate-limit headers. It
	// may hold only some of the account's limits; each one replaces the limit of the same ID in
	// core's last reading. Core takes it out of the event before anything else reads the event.
	AccountQuota *Quota `json:"account_quota,omitempty"`
	// AccountQuotaAt is when the extension read what AccountQuota shows, such as the upstream's
	// headers, in Unix milliseconds; the earliest such time when it joins several reads. Core keeps
	// a quota block that started after it. Zero means the time core takes the event.
	AccountQuotaAt int64 `json:"account_quota_at,omitempty"`

	// Raw is the upstream data the event came from, for diagnostics. In a native event it is the
	// event's content: upstream data the model has no place for, such as OpenAI choices after
	// the first, in the reply's format (ResponseInfo.Format). A client format that matches writes
	// it back; others leave it out.
	Raw json.RawMessage `json:"raw,omitempty"`
}

func (e Event) Terminal() bool { return e.Type == EventFinish || e.Type == EventError }

type ResponseInfo struct {
	ID string `json:"id"`
	// Model is the model that actually served the request.
	Model   string `json:"model"`
	Created int64  `json:"created,omitempty"`
	// Format is the upstream format the reply came from. The upstream data kept in the reply
	// (Raw fields, native events, usage raw) is in this format.
	Format string `json:"format,omitempty"`
	// Raw holds the upstream's reply-level fields that have no place in the model, as one JSON
	// object; for OpenAI Chat Completions, fields such as system_fingerprint.
	Raw         json.RawMessage `json:"raw,omitempty"`
	Translation *Translation    `json:"translation,omitempty"`
	// Headers holds the upstream's documented rate-limit response headers (protocol minor
	// version 34), keyed by lower-case name. Only headers from the explicit allowlist for
	// Format are carried, and only values of a documented shape (ValidRateLimitHeaderValue: an
	// integer, an RFC 3339 time or a duration); no cookie, token or text ID. A numeric ID cannot be
	// told from a number and is carried.
	Headers map[string]string `json:"headers,omitempty"`
	// ContextEdits is the context_management object core applied on this attempt, when it cleared
	// tool results itself. Empty when this attempt cleared nothing. It is not sent to the extension.
	ContextEdits json.RawMessage `json:"-"`
}

const (
	ItemMessage   = "message"
	ItemReasoning = "reasoning"
	ItemToolCall  = "tool_call"
)

// OpaqueDevin is the Opaque.Format of a Devin reasoning signature, which has no native format.
// A Messages client carries it in the thinking block's signature and a streamed Gemini reply in a
// thought part's thoughtSignature; both give it back on the next turn.
const OpaqueDevin = "devin"

// Opaque is reasoning state only its provider can read, with the format it came from.
type Opaque struct {
	Format string `json:"format"`
	Data   string `json:"data"`
}

type ItemStart struct {
	Kind   string `json:"kind"`
	CallID string `json:"call_id,omitempty"`
	Name   string `json:"name,omitempty"`
	// ReasoningField, on a reasoning item (protocol minor version 65), is the name of the field the
	// upstream's Chat reply carried the reasoning in: ReasoningFieldReasoning or
	// ReasoningFieldReasoningContent. A Chat client gets the reasoning under it, so the client
	// sends it back under the name the upstream reads.
	ReasoningField string `json:"reasoning_field,omitempty"`
}

const (
	ReasoningFieldReasoning        = "reasoning"
	ReasoningFieldReasoningContent = "reasoning_content"
)

const (
	FinishStop          = "stop"
	FinishLength        = "length"
	FinishToolCalls     = "tool_calls"
	FinishContentFilter = "content_filter"
	FinishOther         = "other"
)

// RawReason keeps the upstream's own value.
type Finish struct {
	Reason    string `json:"reason"`
	RawReason string `json:"raw_reason,omitempty"`
}

// Usage counts tokens. A nil field was not reported, which is different from zero.
// InputTokens is every input token, cached or not; CachedInputTokens (read from a cache) and
// CacheWriteInputTokens (written to one) are the parts of it the provider reports separately.
// CacheWrite1hInputTokens is the part of CacheWriteInputTokens written to a one-hour cache, which
// Anthropic prices above a five-minute write.
// CostUSD is what the upstream itself says the request cost, in US dollars.
type Usage struct {
	InputTokens             *int64          `json:"input_tokens,omitempty"`
	OutputTokens            *int64          `json:"output_tokens,omitempty"`
	CachedInputTokens       *int64          `json:"cached_input_tokens,omitempty"`
	CacheWriteInputTokens   *int64          `json:"cache_write_input_tokens,omitempty"`
	CacheWrite1hInputTokens *int64          `json:"cache_write_1h_input_tokens,omitempty"`
	ReasoningTokens         *int64          `json:"reasoning_tokens,omitempty"`
	CostUSD                 *float64        `json:"cost_usd,omitempty"`
	Raw                     json.RawMessage `json:"raw,omitempty"`
}

const (
	CodeInvalidRequest = "invalid_request"
	CodeAuth           = "auth"
	CodePermission     = "permission"
	CodeAccountClosed  = "account_closed"
	CodeNotFound       = "not_found"
	CodeRateLimit      = "rate_limit"
	CodeQuota          = "quota"
	CodeUnsupported    = "unsupported"
	CodeUpstream       = "upstream"
	CodeUnavailable    = "unavailable"
	CodeCancelled      = "cancelled"
	CodeInternal       = "internal"

	// Produced by core, not by extensions.
	CodeExtensionCrashed     = "extension_crashed"
	CodeExtensionProtocol    = "extension_protocol"
	CodeExtensionUnavailable = "extension_unavailable"
	// CodeExtensionTimeout: the extension sent core nothing at all on a call for longer than
	// it promised to (as long as the account's timeouts let the upstream stay quiet, plus a minute),
	// or it did not finish a login, refresh, models, check or quota call within core's own limit
	// for that call (for a login, also within its caller's deadline).
	CodeExtensionTimeout = "extension_timeout"
)

const (
	ScopeRequest    = "request"
	ScopeCredential = "credential"
	ScopeModel      = "model"
	ScopeEndpoint   = "endpoint"
)

type Error struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	Status       int    `json:"status,omitempty"`
	ProviderCode string `json:"provider_code,omitempty"`
	// Retryable is true only when the upstream certainly did not run the request, or when it timed
	// out before its first response byte.
	Retryable    bool            `json:"retryable,omitempty"`
	Scope        string          `json:"scope,omitempty"`
	RetryAfterMS int64           `json:"retry_after_ms,omitempty"`
	Raw          json.RawMessage `json:"raw,omitempty"`
	// Usage is what the upstream reported using before the failure, when it reported any: a
	// reply that fails partway may still have cost tokens.
	Usage *Usage `json:"usage,omitempty"`
	// QuotaWindowMinutes is, for a quota error, the length in minutes of the usage window that
	// is used up, when the upstream said (protocol 0.6).
	QuotaWindowMinutes int64 `json:"quota_window_minutes,omitempty"`
	// LimitResetsAt is when a used-up limit resets by itself, in Unix seconds, on an error whose
	// limit may open sooner, such as when the person adds credit (protocol 0.73). Core tells
	// people the time and keeps trying; RetryAfterMS is the time before which core does not.
	LimitResetsAt int64 `json:"limit_resets_at,omitempty"`
	// Dropped is set only on a refusal under the reject drop policy: the paths of the request's
	// parts the upstream's format cannot carry (protocol 0.16). Core tells such a refusal from an
	// account that cannot serve the call by it.
	Dropped []string `json:"dropped,omitempty"`
	// Headers holds the upstream's documented rate-limit response headers on an error reply
	// (protocol minor version 34), keyed by lower-case name. Only headers from the explicit
	// allowlist are carried, and only values of a documented shape (ValidRateLimitHeaderValue: an
	// integer, an RFC 3339 time or a duration); no cookie, token or text ID. A numeric ID cannot be
	// told from a number and is carried.
	Headers map[string]string `json:"headers,omitempty"`
	// UsageLimit, set only by core, marks the final usage-limit reply: every account for the
	// request is out of quota until a reset the upstream named (routing's usage-limit quota
	// response mode). It never travels over the protocol.
	UsageLimit    *UsageLimit `json:"-"`
	PinnedAccount string      `json:"-"`
	// Exhausted, set only by core, marks the error that ends a request no account that serves
	// its model could take: when the soonest of them can take one again. It never travels over
	// the protocol.
	Exhausted *Exhausted `json:"-"`
	// QuotaResetsAt, set only by core, is when the soonest account for the request gets its quota
	// back, on an error that ends a request every account for which is out of quota until a reset
	// the upstream named (routing's usage-limit quota response mode). It never travels over the
	// protocol.
	QuotaResetsAt time.Time `json:"-"`
	// Explain, set only by core, says what routing tried for the request and which accounts it
	// left out, for the `pluxy` member of the error a client gets. It never travels over the
	// protocol.
	Explain *Explain `json:"-"`
	// RefusedBy, set only by core, is the ID of the package whose rule or hook refused the request
	// or ended its reply. It never travels over the protocol.
	RefusedBy string `json:"-"`
	// Paused, set only by core, is the provider package whose accounts routing held back because
	// it kept failing, when that is why the request ended. It never travels over the protocol.
	Paused string `json:"-"`
	// Routed, set only by core, is the same explanation for core's own log: routing sets it on
	// every error that ends a request, also when routing.explain keeps Explain from the client.
	// It never travels over the protocol or reaches a client.
	Routed *Explain `json:"-"`
}

// Exhausted says when an account that serves a request's model can take a request again, for the
// error of a request none could take. Until is when the soonest of them is eligible again; the
// zero time when none will be until a person acts, because every one is turned off, waits for a
// new sign-in, was closed by its provider or has no running provider. At is when routing found
// it. Retryable is set when routing's quota response mode is retryable, Until is known and every
// account is out of quota until then: the client is told to retry at Until, whatever the wait.
type Exhausted struct {
	At, Until time.Time
	Retryable bool
}

// Explain is the `pluxy` member of a client's error: what routing did for the request. It holds
// codes and times, never the words of an upstream's reply.
type Explain struct {
	// Model is the model the request asked for, for the log line; it is not in the client's
	// `pluxy` member.
	Model string `json:"-"`
	// Trace is the request's trace ID, as the X-CPA-TRACE-ID header has it.
	Trace string `json:"trace,omitempty"`
	// Tried are the attempts the request made, in order.
	Tried   []Tried   `json:"tried"`
	LeftOut []LeftOut `json:"left_out"`
}

// Tried is one attempt: the account (its public ID), its provider, the model sent upstream and
// how it ended, by the code of the error (for example rate_limit or quota).
type Tried struct {
	// ID is the account's ID as the config and core's log name it, set only in the log's copy
	// of the explanation (Error.Routed); never sent to a client.
	ID       string `json:"-"`
	Account  string `json:"account"`
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Result   string `json:"result"`
	// StartMS and TookMS time the attempt in usage records: how long after the request arrived
	// it began and how long it ran. TookMS is at least 1 when the attempt was timed.
	StartMS int64 `json:"start_ms,omitempty"`
	TookMS  int64 `json:"took_ms,omitempty"`
}

// LeftOut is an account that serves the request's model and was not tried. State is the
// account's health (ok, cooling, exhausted, needs_login, banned, disabled,
// broken or waiting_for_home), paid_usage while its plan limits for the model are used up and
// only paid extra usage is left, which the account's spend_paid_usage does not allow, paused while
// routing holds back every account of its provider after the provider kept failing, busy while
// the account was at its concurrency limit, skipped when the request's limits ended it before the
// account's turn, quota_only when it only shows its quota, or other_pool when it is the same
// provider's other kind of access (a subscription or an API key), which a request does not move to
// unless a chain step names it. Until is when the block that holds it ends, when known.
type LeftOut struct {
	// ID is the account's ID as the config and core's log name it, set only in the log's copy
	// of the explanation (Error.Routed); never sent to a client.
	ID       string     `json:"-"`
	Account  string     `json:"account"`
	Provider string     `json:"provider,omitempty"`
	Model    string     `json:"model,omitempty"`
	State    string     `json:"state"`
	Until    *time.Time `json:"until,omitempty"`
}

// QuotaReset adds resets_at (Unix seconds) and reset_seconds (whole seconds from now, rounded
// up) to o, an error object of a client's reply, when e names when quota returns.
func (e *Error) QuotaReset(o map[string]any) {
	if e.QuotaResetsAt.IsZero() {
		return
	}
	o["resets_at"] = e.QuotaResetsAt.Unix()
	o["reset_seconds"] = int64(WholeSeconds(time.Until(e.QuotaResetsAt)) / time.Second)
}

func (e *Error) Pluxy(o map[string]any) {
	if e.Explain != nil {
		o["pluxy"] = e.Explain
	}
}

// RawJSON returns upstream bytes for a Raw field, which must hold valid JSON: b itself when it is
// valid JSON, otherwise b as a JSON string.
func RawJSON(b []byte) json.RawMessage {
	if json.Valid(b) {
		return append(json.RawMessage(nil), b...)
	}
	s, _ := json.Marshal(string(b))
	return s
}

// IsTimeout reports whether e is a timeout, identified by its extension_timeout code.
func (e *Error) IsTimeout() bool {
	return e != nil && e.Code == CodeExtensionTimeout
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func Int64(v int64) *int64 { return &v }
