package api

import (
	_ "embed"
	"encoding/json"
	"maps"
	"net/http"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed openapi.yaml
var openapiYAML []byte

// openapiDoc is the OpenAPI document converted to JSON once.
var openapiDoc = sync.OnceValues(func() (map[string]any, error) {
	var doc map[string]any
	err := yaml.Unmarshal(openapiYAML, &doc)
	return doc, err
})

// handleOpenAPI serves the OpenAPI 3.1 description of the API with the running version.
func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	doc, err := openapiDoc()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "openapi: "+err.Error())
		return
	}
	info, _ := doc["info"].(map[string]any)
	info = maps.Clone(info)
	info["version"] = s.version
	out := maps.Clone(doc)
	out["info"] = info
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}
