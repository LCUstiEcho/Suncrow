package postex

import (
	"encoding/base64"
	"fmt"
	"strings"
)

const (
	// Windows cmd.exe is limited to about 8191 characters; base64 expands by
	// 4/3, so 2 KiB raw stays comfortably below the limit.
	uploadChunkWindows = 2 << 10
	uploadChunkPOSIX   = 4 << 10
	// Download responses are capped at 1 MiB. 256 KiB raw is ~350 KiB of
	// base64, leaving room for the shell's own output.
	downloadChunkBytes = 256 << 10
)

func FileRisk(action string) RiskAssessment {
	switch action {
	case "file_list":
		return RiskAssessment{Tier: "L2", Reason: "file listing is read-only"}
	case "file_read", "download":
		return RiskAssessment{Tier: "L3", Reason: "reads target file content"}
	case "file_mkdir":
		return RiskAssessment{Tier: "L3", Reason: "creates a directory on the target"}
	case "file_write", "upload":
		return RiskAssessment{Tier: "L4", Reason: "writes data to the target filesystem"}
	case "file_rename":
		return RiskAssessment{Tier: "L4", Reason: "renames or replaces a target path"}
	case "file_delete":
		return RiskAssessment{Tier: "L5", Reason: "deletes a target file"}
	default:
		return RiskAssessment{Tier: "L5", Reason: "unknown file action"}
	}
}

func shellQuotePOSIX(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func shellQuoteWindows(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func powerShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func fileListCommand(targetOS, path string) string {
	if targetOS == "windows" {
		return "dir /a " + shellQuoteWindows(path)
	}
	return "ls -la " + shellQuotePOSIX(path)
}

func fileReadCommand(targetOS, path string) string {
	if targetOS == "windows" {
		return "type " + shellQuoteWindows(path)
	}
	return "cat " + shellQuotePOSIX(path)
}

func fileMkdirCommand(targetOS, path string) string {
	if targetOS == "windows" {
		q := shellQuoteWindows(path)
		return "if not exist " + q + " mkdir " + q
	}
	return "mkdir -p " + shellQuotePOSIX(path)
}

func fileDeleteCommand(targetOS, path string) string {
	if targetOS == "windows" {
		return "del /q /f " + shellQuoteWindows(path)
	}
	return "rm -f " + shellQuotePOSIX(path)
}

func fileRenameCommand(targetOS, oldPath, newPath string) string {
	if targetOS == "windows" {
		return "move /y " + shellQuoteWindows(oldPath) + " " + shellQuoteWindows(newPath)
	}
	return "mv -f " + shellQuotePOSIX(oldPath) + " " + shellQuotePOSIX(newPath)
}

func writeTempPath(path string, actionID int64) string {
	return fmt.Sprintf("%s.suncrow-%d.tmp", path, actionID)
}

func uploadChunkSize(targetOS string) int {
	if targetOS == "windows" {
		return uploadChunkWindows
	}
	return uploadChunkPOSIX
}

func writeChunkCommand(targetOS, tempPath string, chunk []byte, first bool) string {
	b64 := base64.StdEncoding.EncodeToString(chunk)
	if targetOS == "windows" {
		q := powerShellQuote(tempPath)
		if first {
			return `powershell -NoProfile -NonInteractive -Command "[IO.File]::WriteAllBytes(` + q + `,[Convert]::FromBase64String('` + b64 + `'))"`
		}
		return `powershell -NoProfile -NonInteractive -Command "$b=[Convert]::FromBase64String('` + b64 + `');$f=[IO.File]::Open(` + q + `,'Append');$f.Write($b,0,$b.Length);$f.Close()"`
	}
	q := shellQuotePOSIX(tempPath)
	op := ">"
	if !first {
		op = ">>"
	}
	return "printf %s " + shellQuotePOSIX(b64) + " | base64 -d " + op + " " + q
}

func finalizeWriteCommand(targetOS, tempPath, path string) string {
	if targetOS == "windows" {
		return "move /y " + shellQuoteWindows(tempPath) + " " + shellQuoteWindows(path)
	}
	return "mv -f " + shellQuotePOSIX(tempPath) + " " + shellQuotePOSIX(path)
}

func fileSizeCommand(targetOS, path string) string {
	if targetOS == "windows" {
		return `powershell -NoProfile -NonInteractive -Command "(Get-Item -LiteralPath ` + powerShellQuote(path) + `).Length"`
	}
	return "wc -c < " + shellQuotePOSIX(path)
}

func downloadChunkCommand(targetOS, path string, offset int64, size int) string {
	if targetOS == "windows" {
		return fmt.Sprintf(`powershell -NoProfile -NonInteractive -Command "$fs=[IO.File]::OpenRead(%s);$fs.Seek(%d,'Begin')|Out-Null;$b=New-Object byte[] %d;$n=$fs.Read($b,0,$b.Length);$fs.Close();[Convert]::ToBase64String($b,0,$n)"`,
			powerShellQuote(path), offset, size)
	}
	// Every download chunk is aligned to the chunk size, so dd can skip whole
	// blocks. stderr is dropped so only the base64 payload is captured.
	block := int64(size)
	if block <= 0 {
		block = downloadChunkBytes
	}
	return fmt.Sprintf("dd if=%s bs=%d skip=%d count=1 2>/dev/null | base64 | tr -d '\\n'",
		shellQuotePOSIX(path), block, offset/block)
}
