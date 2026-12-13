package minecraft

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	MaxLogLines = 1000
	maxLogBytes = 512 << 10
)

var (
	ErrNoLogContainer = errors.New("no matching Minecraft container")
	ansiEscape        = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
)

// ServerLogs reads only the current world's container, including one that
// exited during startup. Use its immutable ID in case it is recreated mid-read.
func ServerLogs(ctx context.Context, world string, tail int) (text string, truncated bool, err error) {
	if tail < 1 || tail > MaxLogLines {
		return "", false, errors.New("invalid log line count")
	}
	file, err := GetComposeFile(&MinecraftConfig{WorldName: world})
	if err != nil {
		return "", false, err
	}
	home := filepath.Dir(file)
	ignored, err := ignoredWorlds(home)
	if err != nil {
		return "", false, err
	}
	dir, err := os.Lstat(filepath.Join(home, world))
	if err != nil {
		return "", false, err
	}
	if ignored[world] || !dir.IsDir() {
		return "", false, os.ErrNotExist
	}

	// A matching name alone could belong to an unrelated Docker project.
	containers, err := exec.CommandContext(ctx, "docker", "ps", "--all", "--no-trunc",
		"--filter", "label=com.docker.compose.service="+world, "--format",
		`{{.Names}}	{{.ID}}	{{.Label "com.docker.compose.project.config_files"}}`).Output()
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(string(containers), "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 || fields[0] != world+"-minecraft" || fields[2] != file {
			continue
		}
		var output logTail
		cmd := exec.CommandContext(ctx, "docker", "logs", "--tail", strconv.Itoa(tail), fields[1])
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Run(); err != nil {
			return "", false, err
		}
		return cleanLogLines(output.buf.String(), tail), output.truncated, nil
	}
	return "", false, ErrNoLogContainer
}

func cleanLogLines(text string, tail int) string {
	// Docker counts records. Progress output may use bare carriage returns
	// inside a record, so enforce the displayed line count as well.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	end := len(strings.TrimSuffix(text, "\n"))
	for i := 0; i < tail; i++ {
		end = strings.LastIndexByte(text[:end], '\n')
		if end < 0 {
			break
		}
	}
	text = ansiEscape.ReplaceAllString(text[end+1:], "")
	return strings.ToValidUTF8(text, "")
}

// Retain the newest bytes even when a single log line exceeds the limit.
type logTail struct {
	buf       bytes.Buffer
	truncated bool
}

func (t *logTail) Write(p []byte) (int, error) {
	n := len(p)
	if excess := t.buf.Len() + n - maxLogBytes; excess > 0 {
		t.truncated = true
		t.buf.Next(excess)
		if n > maxLogBytes {
			p = p[n-maxLogBytes:]
		}
	}
	t.buf.Write(p)
	return n, nil
}
