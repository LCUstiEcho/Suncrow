package server

import (
	"strings"
	"testing"
)

func TestEnrollmentBinaryNames(t *testing.T) {
	tests := []struct {
		channel string
		linux   string
		windows string
	}{
		{"modern", "./suncrow-runner", `.\suncrow-runner.exe`},
		{"legacy", "./suncrow-runner-legacy", `.\suncrow-runner-legacy.exe`},
		{"", "./suncrow-runner", `.\suncrow-runner.exe`},
	}
	for _, tt := range tests {
		linux, windows := enrollmentBinaryNames(tt.channel)
		if linux != tt.linux || windows != tt.windows {
			t.Fatalf("channel %q = (%q, %q), want (%q, %q)",
				tt.channel, linux, windows, tt.linux, tt.windows)
		}
	}
}

func enrollmentCommandTestInput() proxyEnrollmentCommandInput {
	return proxyEnrollmentCommandInput{
		Channel:         "modern",
		Mode:            "tunnel",
		PanelURL:        "https://panel.example:8443",
		DownloadBaseURL: "https://panel.example:9443",
		Token:           "sc_enroll_0123456789abcdef0123456789abcdef",
		CAFingerprint:   "sha256:abcdef0123456789",
		DataDirLinux:    "/var/lib/suncrow/agent",
		DataDirWindows:  `C:\ProgramData\Suncrow\agent`,
		LinuxChecksums: map[string]string{
			"amd64": strings.Repeat("a", 64),
			"arm64": strings.Repeat("b", 64),
		},
		WindowsChecksum: strings.Repeat("c", 64),
	}
}

func requireContains(t *testing.T, label, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s missing %q:\n%s", label, want, text)
		}
	}
}

func requireNotContains(t *testing.T, label, text string, unwanted ...string) {
	t.Helper()
	for _, item := range unwanted {
		if strings.Contains(text, item) {
			t.Errorf("%s unexpectedly contains %q:\n%s", label, item, text)
		}
	}
}

func requireOrdered(t *testing.T, label, text string, parts ...string) {
	t.Helper()
	last := -1
	for _, part := range parts {
		index := strings.Index(text, part)
		if index < 0 {
			t.Fatalf("%s missing %q:\n%s", label, part, text)
		}
		if index <= last {
			t.Errorf("%s expected %q after previous step:\n%s", label, part, text)
		}
		last = index
	}
}

func TestEnrollmentBinaryPaths(t *testing.T) {
	tests := []struct {
		channel string
		linux   string
		windows string
	}{
		{"modern", "/usr/local/bin/suncrow-runner", `C:\Program Files\Suncrow\suncrow-runner.exe`},
		{"legacy", "/usr/local/bin/suncrow-runner-legacy", `C:\Program Files\Suncrow\suncrow-runner-legacy.exe`},
		{"", "/usr/local/bin/suncrow-runner", `C:\Program Files\Suncrow\suncrow-runner.exe`},
	}
	for _, tt := range tests {
		linux, windows := enrollmentBinaryPaths(tt.channel)
		if linux != tt.linux || windows != tt.windows {
			t.Fatalf("channel %q = (%q, %q), want (%q, %q)",
				tt.channel, linux, windows, tt.linux, tt.windows)
		}
	}
}

func TestModernEnrollmentCommandsInstallStablePath(t *testing.T) {
	commands := buildProxyEnrollmentCommands(enrollmentCommandTestInput())

	if commands.InstallLinux != `curl -fsSL 'https://panel.example:9443/api/proxy/agent/install/linux?token=sc_enroll_0123456789abcdef0123456789abcdef' | sudo sh` {
		t.Errorf("unexpected linux short install command: %q", commands.InstallLinux)
	}
	if commands.InstallWindows != `powershell -NoProfile -ExecutionPolicy Bypass -Command "irm 'https://panel.example:9443/api/proxy/agent/install/windows?token=sc_enroll_0123456789abcdef0123456789abcdef' | iex"` {
		t.Errorf("unexpected windows short install command: %q", commands.InstallWindows)
	}

	requireContains(t, "linux one-click", commands.OneClickLinux,
		"set -eu",
		`TMP="$(mktemp /tmp/suncrow-runner.XXXXXX)"`,
		`curl -fsSL "$URL" -o "$TMP"`,
		`wget -qO "$TMP" "$URL"`,
		`sha256sum -c -`,
		`shasum -a 256 -c -`,
		`install -m 0755 "$TMP" '/usr/local/bin/suncrow-runner'`,
		`BIN='/usr/local/bin/suncrow-runner'`,
		`$SUDO "$BIN" enroll `,
		`--run=false`,
		`$SUDO "$BIN" install-service --data-dir '/var/lib/suncrow/agent'`,
		`$SUDO systemctl restart suncrow-agent`,
	)
	requireContains(t, "linux download step", commands.DownloadLinux,
		`BASE='https://panel.example:9443'`,
		`TOKEN='sc_enroll_0123456789abcdef0123456789abcdef'`,
		`https://panel.example:9443`, // patched through BASE variable at runtime
		`/api/proxy/agent/modern/linux/$ARCH?token=$TOKEN`,
		`x86_64|amd64) ARCH="amd64"; SUM=`,
		`aarch64|arm64) ARCH="arm64"; SUM=`,
		`install -m 0755 "$TMP" '/usr/local/bin/suncrow-runner'`,
		`trap - EXIT`,
	)
	// BASE is kept in a variable so shell quoting never needs to splice a URL
	// literal containing $ARCH into the command text.
	requireNotContains(t, "linux download step literal URL", commands.DownloadLinux,
		`https://panel.example:9443/api/proxy/agent`)
	requireNotContains(t, "linux download step", commands.DownloadLinux,
		" enroll ",
		" install-service ",
	)
	requireContains(t, "linux setup step", commands.SetupLinux,
		`BIN='/usr/local/bin/suncrow-runner'`,
		`[ -x "$BIN" ]`,
		`enroll --panel 'https://panel.example:8443'`,
		`--run=false`,
		`install-service --data-dir '/var/lib/suncrow/agent'`,
		`systemctl restart suncrow-agent`,
	)
	requireNotContains(t, "linux setup step", commands.SetupLinux,
		"mktemp",
		"curl -fsSL",
		"wget -qO",
	)

	requireContains(t, "windows download step", commands.DownloadWindows,
		`$bin = 'C:\Program Files\Suncrow\suncrow-runner.exe'`,
		`$tmp = Join-Path ([IO.Path]::GetTempPath())`,
		`Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $tmp`,
		`Get-FileHash -Algorithm SHA256`,
		strings.Repeat("c", 64),
		`Unblock-File -LiteralPath $tmp`,
		`Copy-Item -LiteralPath $tmp -Destination $bin -Force`,
		`finally {`,
		`Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue`,
	)
	requireNotContains(t, "windows download step", commands.DownloadWindows,
		`& $tmp enroll`,
		`install-service`,
	)
	requireContains(t, "windows setup step", commands.SetupWindows,
		`$bin = 'C:\Program Files\Suncrow\suncrow-runner.exe'`,
		`if (-not (Test-Path -LiteralPath $bin -PathType Leaf))`,
		`& $bin enroll `,
		`--run=false`,
		`sc.exe delete SuncrowAgent`,
		`& $bin install-service --data-dir "C:\ProgramData\Suncrow\agent"`,
		`Start-Service -Name 'SuncrowAgent'`,
		`WaitForStatus('Running'`,
	)
	requireNotContains(t, "windows setup step", commands.SetupWindows,
		`Invoke-WebRequest`,
		`Get-FileHash`,
	)
	requireContains(t, "windows one-click", commands.OneClickWindows,
		`$tmp = Join-Path ([IO.Path]::GetTempPath())`,
		`Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $tmp`,
		`& $tmp enroll `,
		`& sc.exe delete SuncrowAgent | Out-Null`,
		`Copy-Item -LiteralPath $tmp -Destination $bin -Force`,
		`& $bin install-service --data-dir "C:\ProgramData\Suncrow\agent"`,
		`Start-Service -Name 'SuncrowAgent'`,
	)
	requireNotContains(t, "windows one-click", commands.OneClickWindows,
		`& $tmp install-service`,
	)
	requireOrdered(t, "windows one-click", commands.OneClickWindows,
		`& $tmp enroll `,
		`& sc.exe delete SuncrowAgent`,
		`Copy-Item -LiteralPath $tmp -Destination $bin -Force`,
		`& $bin install-service `,
		`Start-Service -Name 'SuncrowAgent'`,
	)
}

func TestEnrollmentCommandsUseWorkerEgressFlag(t *testing.T) {
	in := enrollmentCommandTestInput()
	in.Mode = "worker"
	in.WorkerMode = true
	commands := buildProxyEnrollmentCommands(in)

	requireContains(t, "linux setup", commands.SetupLinux,
		`--execution-mode 'worker'`,
		`--egress-listen 0.0.0.0:0`,
		`install-service --data-dir '/var/lib/suncrow/agent' --egress-listen 0.0.0.0:0`,
	)
	requireContains(t, "windows setup", commands.SetupWindows,
		`--execution-mode "worker"`,
		`--egress-listen 0.0.0.0:0`,
		`install-service --data-dir "C:\ProgramData\Suncrow\agent" --egress-listen 0.0.0.0:0`,
	)
}

func TestLegacyEnrollmentCommands(t *testing.T) {
	in := enrollmentCommandTestInput()
	in.Channel = "legacy"
	in.LinuxChecksums = map[string]string{"amd64": strings.Repeat("d", 64)}
	commands := buildProxyEnrollmentCommands(in)

	if commands.BinaryPathLinux != "/usr/local/bin/suncrow-runner-legacy" ||
		commands.BinaryPathWindows != `C:\Program Files\Suncrow\suncrow-runner-legacy.exe` {
		t.Fatalf("unexpected legacy paths: %q, %q", commands.BinaryPathLinux, commands.BinaryPathWindows)
	}
	requireContains(t, "legacy linux download", commands.DownloadLinux,
		`/api/proxy/agent/legacy/linux/$ARCH?token=$TOKEN`,
		`x86_64|amd64) ARCH="amd64"; SUM=`,
	)
	requireNotContains(t, "legacy linux download", commands.DownloadLinux,
		`aarch64|arm64)`,
	)
	requireContains(t, "legacy linux setup", commands.SetupLinux,
		`BIN='/usr/local/bin/suncrow-runner-legacy'`,
		`--build-channel 'legacy'`,
		`enroll `,
	)
	requireNotContains(t, "legacy linux setup", commands.SetupLinux,
		`--run=false`,
		`install-service`,
		`systemctl restart`,
	)
	requireContains(t, "legacy windows download", commands.DownloadWindows,
		`$bin = 'C:\Program Files\Suncrow\suncrow-runner-legacy.exe'`,
		`/api/proxy/agent/legacy/windows/amd64?token=`,
	)
}

func TestEnrollmentCommandsFallbackWithoutBundledBinary(t *testing.T) {
	in := enrollmentCommandTestInput()
	in.Channel = "legacy"
	in.LinuxChecksums = nil
	in.WindowsChecksum = ""
	commands := buildProxyEnrollmentCommands(in)

	requireContains(t, "linux fallback download", commands.DownloadLinux,
		`SRC='./suncrow-runner-legacy'`,
		`[ -f "$SRC" ]`,
		`install -m 0755 "$SRC" '/usr/local/bin/suncrow-runner-legacy'`,
	)
	requireNotContains(t, "linux fallback download", commands.DownloadLinux,
		"mktemp",
		"curl -fsSL",
		"sha256sum",
	)
	requireContains(t, "linux fallback one-click", commands.OneClickLinux,
		`SRC='./suncrow-runner-legacy'`,
		`BIN='/usr/local/bin/suncrow-runner-legacy'`,
		`$SUDO "$BIN" enroll `,
	)
	requireContains(t, "windows fallback download", commands.DownloadWindows,
		`$bin = 'C:\Program Files\Suncrow\suncrow-runner-legacy.exe'`,
		`$src = '.\suncrow-runner-legacy.exe'`,
		`if (-not (Test-Path -LiteralPath $src -PathType Leaf))`,
		`Copy-Item -LiteralPath $src -Destination $bin -Force`,
	)
	requireNotContains(t, "windows fallback download", commands.DownloadWindows,
		`Invoke-WebRequest`,
		`Get-FileHash`,
	)
	requireContains(t, "windows fallback one-click", commands.OneClickWindows,
		`& $src enroll `,
		`& sc.exe delete SuncrowAgent`,
		`Copy-Item -LiteralPath $src -Destination $bin -Force`,
		`& $bin install-service `,
	)
	requireOrdered(t, "windows fallback one-click", commands.OneClickWindows,
		`& $src enroll `,
		`& sc.exe delete SuncrowAgent`,
		`Copy-Item -LiteralPath $src -Destination $bin -Force`,
		`& $bin install-service `,
		`Start-Service -Name 'SuncrowAgent'`,
	)
}

func TestWindowsDownloadCommandQuotesPanelBaseAndToken(t *testing.T) {
	in := enrollmentCommandTestInput()
	in.DownloadBaseURL = "https://panel.example:9443/o'brien"
	in.Token = "sc_enroll_quote'test_0123456789abcdef"
	commands := buildProxyEnrollmentCommands(in)

	requireContains(t, "windows download quoting", commands.DownloadWindows,
		`$base = 'https://panel.example:9443/o''brien'`,
		`$url = $base + '/api/proxy/agent/modern/windows/amd64?token=' + 'sc_enroll_quote''test_0123456789abcdef'`,
	)
	requireContains(t, "linux short install quoting", commands.InstallLinux,
		`curl -fsSL 'https://panel.example:9443/o'\''brien/api/proxy/agent/install/linux?token=sc_enroll_quote'\''test_0123456789abcdef' | sudo sh`,
	)
	requireContains(t, "windows short install quoting", commands.InstallWindows,
		`powershell -NoProfile -ExecutionPolicy Bypass -Command "irm 'https://panel.example:9443/o''brien/api/proxy/agent/install/windows?token=sc_enroll_quote''test_0123456789abcdef' | iex"`,
	)
}

func TestShortInstallCommandsRequireDownloadBaseURL(t *testing.T) {
	in := enrollmentCommandTestInput()
	in.DownloadBaseURL = ""
	commands := buildProxyEnrollmentCommands(in)
	if commands.InstallLinux != "" || commands.InstallWindows != "" {
		t.Fatalf("expected empty short install commands, got %q / %q", commands.InstallLinux, commands.InstallWindows)
	}
}
