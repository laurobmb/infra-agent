package brain

import (
	"regexp"
	"strconv"
	"strings"
)

// ExtractReportBlock extrai o trecho entre os marcadores de relatório do stdout do Ansible.
func ExtractReportBlock(stdout, startMarker, endMarker string) (string, int) {
	lines := strings.Split(stdout, "\n")
	var block []string
	inBlock := false
	usePct := -1

	rePct := regexp.MustCompile(`USE_PERCENT(?:_BEFORE)?:\s*(\d+)%`)
	for _, line := range lines {
		trimmed := strings.TrimSpace(strings.Trim(line, `",`))
		if strings.Contains(trimmed, startMarker) {
			inBlock = true
			continue
		}
		if strings.Contains(trimmed, endMarker) {
			break
		}
		if inBlock {
			trimmed = strings.ReplaceAll(trimmed, `\n`, "\n")
			block = append(block, trimmed)
			if m := rePct.FindStringSubmatch(trimmed); len(m) == 2 {
				if v, err := strconv.Atoi(m[1]); err == nil {
					usePct = v
				}
			}
		}
	}

	if len(block) == 0 {
		if len(lines) > 30 {
			lines = lines[len(lines)-30:]
		}
		return strings.Join(lines, "\n"), usePct
	}
	return strings.Join(block, "\n"), usePct
}
