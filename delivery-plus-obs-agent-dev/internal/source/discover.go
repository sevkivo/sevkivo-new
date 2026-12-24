package source

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// container is one Docker container whose json-file log we can read.
type container struct {
	ID      string // full container ID (the directory name)
	LogPath string
	Name    string
	Service string // com.docker.compose.service, if any
	Meta    map[string]string
}

type containerConfig struct {
	Name   string `json:"Name"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

const (
	labelService = "com.docker.compose.service"
	labelProject = "com.docker.compose.project"
)

// discover lists containers under root (normally /var/lib/docker/containers).
// Containers that use another logging driver (no <id>-json.log) are skipped,
// as are directories whose config.v2.json cannot be read yet; the next scan
// retries them.
func discover(root string) ([]container, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []container
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		dir := filepath.Join(root, id)
		logPath := filepath.Join(dir, id+"-json.log")
		if _, err := os.Stat(logPath); err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "config.v2.json"))
		if err != nil {
			continue
		}
		var cc containerConfig
		if err := json.Unmarshal(raw, &cc); err != nil {
			continue
		}
		out = append(out, newContainer(id, logPath, cc))
	}
	return out, nil
}

func newContainer(id, logPath string, cc containerConfig) container {
	short := id
	if len(short) > 12 {
		short = short[:12]
	}
	c := container{
		ID:      id,
		LogPath: logPath,
		Name:    strings.TrimPrefix(cc.Name, "/"),
		Service: cc.Config.Labels[labelService],
		Meta:    map[string]string{"container.id": short},
	}
	set := func(k, v string) {
		if v != "" {
			c.Meta[k] = v
		}
	}
	set("container.name", c.Name)
	set("container.image.name", cc.Config.Image)
	set("service.name", c.Service)
	set("service.namespace", cc.Config.Labels[labelProject])
	return c
}
