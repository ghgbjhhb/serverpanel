package master

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func (a *App) serverReferences() gin.HandlerFunc {
	return func(c *gin.Context) {
		for i := range c.Params {
			param := &c.Params[i]
			if param.Key != "serverID" && !(param.Key == "id" && strings.HasPrefix(c.FullPath(), "/api/v1/servers/:id")) {
				continue
			}
			if c.GetBool("server_ref_resolved") { continue }
			id, _, err := a.resolveMCPServer(param.Value)
			if err != nil {
				if strings.Contains(err.Error(), "ambiguous") {
					c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				continue
			}
			param.Value = id
		}
		if ref := c.Query("server_id"); ref != "" {
			id, _, err := a.resolveMCPServer(ref)
			if err != nil { c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()}); return }
			query := c.Request.URL.Query()
			query.Set("server_id", id)
			c.Request.URL.RawQuery = query.Encode()
		}
		if c.ContentType() == "application/json" && c.Request.Body != nil {
			body, err := io.ReadAll(c.Request.Body)
			if err != nil { c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid request body"}); return }
			var fields map[string]json.RawMessage
			if json.Unmarshal(body, &fields) == nil && fields != nil {
				changed := false
				if raw, ok := fields["server_id"]; ok {
					var ref string
					if json.Unmarshal(raw, &ref) == nil && ref != "" {
						id, _, err := a.resolveMCPServer(ref)
						if err != nil { c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()}); return }
						fields["server_id"], _ = json.Marshal(id)
						changed = true
					}
				}
				if raw, ok := fields["server_ids"]; ok {
					var refs []string
					if json.Unmarshal(raw, &refs) == nil && len(refs) > 0 {
						ids, err := a.resolveMCPServerIDs(refs)
						if err != nil { c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()}); return }
						fields["server_ids"], _ = json.Marshal(ids)
						changed = true
					}
				}
				if changed { body, _ = json.Marshal(fields) }
			}
			c.Request.Body = io.NopCloser(bytes.NewReader(body))
			c.Request.ContentLength = int64(len(body))
		}
		c.Next()
	}
}
