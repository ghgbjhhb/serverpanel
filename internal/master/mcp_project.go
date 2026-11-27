package master

import (
	"encoding/base64"
	"errors"
	"path"
	"strings"

	"github.com/example/server-panel/internal/proto"
)

const mcpScopeProject = "project"

func projectRelative(root, requested string) (string, error) {
	windows := mcpWindowsPath(root)
	if !mcpAbsolutePath(requested) || windows != mcpWindowsPath(requested) {
		return "", errors.New("path must be absolute on the project server")
	}
	if windows {
		root = strings.ReplaceAll(root, "\\", "/")
		requested = strings.ReplaceAll(requested, "\\", "/")
	}
	root, requested = path.Clean(root), path.Clean(requested)
	prefix := strings.TrimRight(root, "/") + "/"
	checkRoot, checkPath := root, requested
	if windows {
		checkRoot, checkPath = strings.ToLower(root), strings.ToLower(requested)
	}
	if checkPath == checkRoot {
		return ".", nil
	}
	if !strings.HasPrefix(checkPath, strings.TrimRight(checkRoot, "/")+"/") {
		return "", errors.New("path is outside the project root")
	}
	// Slice by components instead of lowercased byte lengths (Unicode folds
	// can differ in length). Preserve the actual requested file spelling.
	relative := strings.Split(strings.TrimPrefix(requested, "/"), "/")
	rootParts := strings.Split(strings.TrimPrefix(strings.TrimRight(prefix, "/"), "/"), "/")
	if prefix == "/" {
		rootParts = nil
	}
	if len(relative) <= len(rootParts) {
		return "", errors.New("invalid project path")
	}
	rel := strings.Join(relative[len(rootParts):], "/")
	if windows && strings.Contains(rel, ":") {
		return "", errors.New("alternate streams and device paths are not supported")
	}
	return rel, nil
}

func (a *App) projectFile(link MCPLink, serverID, requested, op string) (*proto.FileOpResultPayload, error) {
	if serverID != link.ProjectServerID || link.ProjectRoot == "" {
		return nil, errors.New("server is outside this project link")
	}
	rel, err := projectRelative(link.ProjectRoot, requested)
	if err != nil {
		return nil, err
	}
	if !a.agentSupports(serverID, "project_files.v1") {
		return nil, errors.New("project links require Agent 0.8.6+ with project_files.v1")
	}
	return a.mcpFileOp(serverID, proto.FileOpPayload{Op: op, Path: link.ProjectRoot, Path2: rel})
}

func (a *App) mcpReadLinkFile(link MCPLink, serverID, filePath string) ([]byte, error) {
	if link.Scope != mcpScopeProject {
		return a.mcpReadFileAll(serverID, filePath)
	}
	res, err := a.projectFile(link, serverID, filePath, "project_read")
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.ContentB64)
}
