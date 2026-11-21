package wordlist

import (
	"bufio"
	"embed"
	"fmt"
	"os"
	"strings"
)

//go:embed data/*.txt
var embedded embed.FS

// Builtin returns the embedded directory+API wordlists, deduplicated.
func Builtin() []string {
	return dedupe(append(read("data/common.txt"), read("data/api.txt")...))
}

// Sensitive returns always-probed sensitive paths (VCS, env, actuators, ...).
func Sensitive() []string {
	return read("data/sensitive.txt")
}

// SwaggerPaths returns well-known Swagger/OpenAPI document locations.
func SwaggerPaths() []string {
	return read("data/swagger-paths.txt")
}

// Load reads external wordlist files, one path per line. Lines starting with #
// are ignored and leading slashes are stripped.
func Load(files []string) ([]string, error) {
	var out []string
	for _, f := range files {
		fp, err := os.Open(f)
		if err != nil {
			return nil, fmt.Errorf("wordlist %s: %w", f, err)
		}
		sc := bufio.NewScanner(fp)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "/")
			if line != "" {
				out = append(out, line)
			}
		}
		err = sc.Err()
		_ = fp.Close()
		if err != nil {
			return nil, fmt.Errorf("wordlist %s: %w", f, err)
		}
	}
	return dedupe(out), nil
}

func read(name string) []string {
	data, err := embedded.ReadFile(name)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, strings.TrimPrefix(line, "/"))
	}
	return out
}

func dedupe(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
