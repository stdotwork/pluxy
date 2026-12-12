package geminigenerate

import (
	"net/url"
	"path"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

var remoteTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
	".bmp":  "image/bmp",
	".heic": "image/heic",
	".heif": "image/heif",
	".avif": "image/avif",
	".pdf":  "application/pdf",
	".txt":  "text/plain",
	".html": "text/html",
	".css":  "text/css",
	".csv":  "text/csv",
	".xml":  "text/xml",
	".rtf":  "text/rtf",
	".json": "application/json",
	".js":   "text/javascript",
	".mp4":  "video/mp4",
	".mpeg": "video/mpeg",
	".mpg":  "video/mpg",
	".mov":  "video/quicktime",
	".avi":  "video/avi",
	".flv":  "video/x-flv",
	".webm": "video/webm",
	".wmv":  "video/wmv",
	".3gp":  "video/3gpp",
}

func youTube(host string) bool {
	switch strings.ToLower(host) {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "youtu.be":
		return true
	}
	return false
}

func remoteFile(p llm.Part, raw string) (map[string]any, string) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, "it is not an https URL Google can fetch"
	}
	mediaType := remoteTypes[strings.ToLower(path.Ext(u.Path))]
	if mediaType == "" && youTube(u.Hostname()) {
		mediaType = "video/mp4"
	}
	if mediaType == "" {
		mediaType = remoteTypes[strings.ToLower(path.Ext(p.Filename))]
	}
	if mediaType == "" {
		return nil, "the media type of the URL cannot be told from its extension or the file's name, and Gemini needs it with a URL"
	}
	return map[string]any{"fileData": map[string]any{"mimeType": mediaType, "fileUri": raw}}, ""
}
