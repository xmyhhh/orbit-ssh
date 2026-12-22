package app

import (
	"regexp"
	"strings"
)

// redactedValue replaces secrets in AI-facing terminal output. The UI and the
// stored terminal history keep the original text; only MCP responses are
// redacted so a routine read_terminal poll cannot copy credentials into an AI
// context window.
const redactedValue = "[REDACTED]"

var (
	privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	quotedSecret    = regexp.MustCompile(`(?i)(["']?(?:password|passwd|pwd|passphrase|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|private[_-]?key)["']?\s*[:=]\s*)(["'])([^"'\r\n]*)(["'])`)
	envSecret       = regexp.MustCompile(`(?i)\b([A-Za-z0-9_]*(?:password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)[A-Za-z0-9_]*)=([^\s"',;]+)`)
	bareSecret      = regexp.MustCompile(`(?i)\b(password|passwd|pwd|passphrase|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|private[_-]?key)\b(\s*[:=]\s*)([^\s"',;]+)`)
	cliSecret       = regexp.MustCompile(`(?i)(^|[\s;|&])(--?(?:password|passwd|pass|passphrase|pw|token|api-key|apikey|secret|client-secret)\s+)(\S+)`)
	sshpassSecret   = regexp.MustCompile(`(?i)\b(sshpass\s+-p\s*)(\S+)`)
	bearerSecret    = regexp.MustCompile(`(?i)\b(Bearer\s+)([A-Za-z0-9._~+/=-]{8,})`)
	basicSecret     = regexp.MustCompile(`(?i)\b(Basic\s+)([A-Za-z0-9+/=]{8,})`)
	urlSecret       = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)([^@\s/]+)(@)`)
	awsKey          = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	githubToken     = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)
	slackToken      = regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)
	googleKey       = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)
	openAIKey       = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`)
	cryptHash       = regexp.MustCompile("\\$(?:1|2[abxy]?|5|6|7|y|argon2(?:id|i|d)?)\\$[^\\s\"'`,;:]+")
	jwtToken        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
)

// redactSecrets masks common password, token, hash and private-key shapes. It
// is intentionally conservative: false positives only hide a value from AI,
// while a missed secret would be copied into the model context.
func redactSecrets(text string) string {
	if text == "" {
		return text
	}
	text = privateKeyBlock.ReplaceAllString(text, "[REDACTED PRIVATE KEY]")
	text = quotedSecret.ReplaceAllString(text, "${1}${2}"+redactedValue+"${4}")
	text = envSecret.ReplaceAllString(text, "${1}="+redactedValue)
	text = bareSecret.ReplaceAllStringFunc(text, func(match string) string {
		parts := bareSecret.FindStringSubmatch(match)
		if len(parts) < 4 || harmlessSecretValue(parts[3]) {
			return match
		}
		return parts[1] + parts[2] + redactedValue
	})
	text = cliSecret.ReplaceAllString(text, "${1}${2}"+redactedValue)
	text = sshpassSecret.ReplaceAllString(text, "${1}"+redactedValue)
	text = bearerSecret.ReplaceAllString(text, "${1}"+redactedValue)
	text = basicSecret.ReplaceAllString(text, "${1}"+redactedValue)
	text = urlSecret.ReplaceAllString(text, "${1}"+redactedValue+"${3}")
	text = awsKey.ReplaceAllString(text, redactedValue)
	text = githubToken.ReplaceAllString(text, redactedValue)
	text = slackToken.ReplaceAllString(text, redactedValue)
	text = googleKey.ReplaceAllString(text, redactedValue)
	text = openAIKey.ReplaceAllString(text, redactedValue)
	text = cryptHash.ReplaceAllString(text, redactedValue)
	text = jwtToken.ReplaceAllString(text, redactedValue)
	return text
}

// harmlessSecretValue keeps documentation and status text readable: a line
// like "password: required" is not a leaked credential.
func harmlessSecretValue(value string) bool {
	switch strings.ToLower(strings.Trim(value, `"'`)) {
	case "", "required", "optional", "none", "null", "nil", "true", "false",
		"yes", "no", "on", "off", "unset", "empty", "redacted", "[redacted]",
		"***", "******", "…", "...":
		return true
	default:
		return false
	}
}
