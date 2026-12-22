package app

import (
	"strings"
	"testing"
)

func TestRedactSecrets(t *testing.T) {
	secret := "hunter2-super-secret"
	// Build provider-shaped fake keys at runtime. Keeping the prefixes apart
	// stops secret scanners from treating this test fixture as a leaked key,
	// while the redactor still sees the complete value.
	awsKey := "AKIA" + "IOSFODNN7EXAMPLE"
	githubToken := "ghp" + "_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	slackToken := "xoxb" + "-" + "1234567890-abcdefghij"
	googleKey := "AIza" + "SyA1234567890abcdefghijklmnopqrstuv"
	openAIKey := "sk" + "-" + "abcdefghijklmnopqrstuvwxyz0123456789"
	jwtToken := "eyJhbGciOiJIUzI1NiJ9" + "." + "eyJzdWIiOiIxMjM0NTY3ODkwIn0" + "." + "abcdefghijklmnopqrstuvwxyz"
	cases := []struct {
		name  string
		input string
		gone  string
		keep  string
	}{
		{"json", `{"username":"root","password":"` + secret + `"}`, secret, `"username":"root"`},
		{"yaml", "database:\n  password: '" + secret + "'\n  host: db", secret, "host: db"},
		{"env", "DB_PASSWORD=" + secret + "\nAPP_ENV=production", secret, "APP_ENV=production"},
		{"bare", "password=" + secret + " user=root", secret, "user=root"},
		{"cli", "mysql --password " + secret + " -h db", secret, "-h db"},
		{"plink", "plink -pw " + secret + " root@example.com", secret, "root@example.com"},
		{"sshpass", "sshpass -p " + secret + " ssh root@example.com", secret, "ssh root@example.com"},
		{"bearer", "Authorization: Bearer " + secret + "abc", secret + "abc", "Authorization:"},
		{"basic", "Authorization: Basic dXNlcjpwYXNzd29yZA== end", "dXNlcjpwYXNzd29yZA==", "Authorization:"},
		{"url", "postgres://app:" + secret + "@db:5432/main", secret, "postgres://app:"},
		{"aws", "key " + awsKey + " end", awsKey, "key "},
		{"github", "token " + githubToken + " end", githubToken, "token "},
		{"slack", "token " + slackToken + " end", slackToken, "token "},
		{"google", "key " + googleKey + " end", googleKey, "key "},
		{"openai", "key " + openAIKey + " end", openAIKey, "key "},
		{"crypt", "root:$5$abcdefgh$abcdefghijklmnopqrstuvwxyz012345:19000:0:99999:7:::", "$5$abcdefgh$abcdefghijklmnopqrstuvwxyz012345", "root:"},
		{"jwt", "token " + jwtToken + " end", jwtToken, "token "},
		{"private-key", "before\n-----BEGIN OPENSSH PRIVATE KEY-----\n" + secret + "\n-----END OPENSSH PRIVATE KEY-----\nafter", secret, "before"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactSecrets(tc.input)
			if strings.Contains(got, tc.gone) {
				t.Fatalf("secret survived redaction: %q", got)
			}
			if !strings.Contains(got, "[REDACTED") {
				t.Fatalf("missing redaction marker: %q", got)
			}
			if tc.keep != "" && !strings.Contains(got, tc.keep) {
				t.Fatalf("redaction removed context %q: %q", tc.keep, got)
			}
		})
	}
}

func TestRedactSecretsKeepsHarmlessText(t *testing.T) {
	input := "Password: required\nPermission denied (publickey,password).\nuser@host's password:"
	if got := redactSecrets(input); got != input {
		t.Fatalf("harmless text changed: %q", got)
	}
}

func TestRedactSecretsHandlesEmptyInput(t *testing.T) {
	if got := redactSecrets(""); got != "" {
		t.Fatalf("empty input changed: %q", got)
	}
}

func TestMCPTerminalReadRedactsSecrets(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	buffer := &terminalOutputBuffer{}
	buffer.append([]byte("DB_PASSWORD=hunter2-super-secret\nready\n"))
	a.localSessions = map[string]*localSession{"local": {name: "PowerShell", output: buffer}}
	defer delete(a.localSessions, "local")
	output, _, err := a.readMCPTerminal("local", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output, "hunter2-super-secret") || !strings.Contains(output, "[REDACTED]") {
		t.Fatalf("terminal read leaked a password: %q", output)
	}
	if !strings.Contains(output, "ready") {
		t.Fatalf("terminal read lost context: %q", output)
	}
}

func TestMCPMetricsRedactsProcessCommand(t *testing.T) {
	summary := buildMCPMetricsSummary(Metrics{
		Processes:    []ProcessMetric{{PID: 1, User: "root", Command: "mysql --password hunter2-super-secret"}},
		ProcessTotal: 1,
	}, 10)
	processes := summary["processes"].([]map[string]any)
	command, _ := processes[0]["command"].(string)
	if strings.Contains(command, "hunter2-super-secret") || !strings.Contains(command, "[REDACTED]") {
		t.Fatalf("process command leaked a password: %q", command)
	}
}

func TestMCPHistorySearchRedactsSecrets(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	a.historyMu.Lock()
	a.history["record"] = TerminalHistoryRecord{ID: "record", Title: "Test", Output: "password=hunter2-super-secret\nready", UpdatedAt: 1}
	a.historyMu.Unlock()
	defer func() {
		a.historyMu.Lock()
		delete(a.history, "record")
		a.historyMu.Unlock()
	}()
	matches, err := a.searchMCPTerminalHistory("ready", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || strings.Contains(matches[0].Snippet, "hunter2-super-secret") {
		t.Fatalf("history search leaked a password: %+v", matches)
	}
	matches, err = a.searchMCPTerminalHistory("hunter2-super-secret", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("history search matched a redacted secret: %+v", matches)
	}
}
