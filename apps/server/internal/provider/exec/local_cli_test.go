package exec

import (
	"context"
	"strings"
	"testing"
)

func TestLocalCLIExecutorsOffByDefault(t *testing.T) {
	bin := writeFakeBinary(t, "auggie", "echo should-not-run\n")
	t.Setenv("AUGGIE_BIN", bin)
	_, err := Chat(context.Background(), "auggie", "sonnet4.6", "", []byte(chatBody))
	if err == nil || !strings.Contains(err.Error(), "local CLI executors are off") {
		t.Fatalf("ungated chat err = %v", err)
	}

	denied := WithLocalCLI(context.Background(), LocalCLIPolicy{Enabled: true})
	_, err = Chat(denied, "auggie", "sonnet4.6", "", []byte(chatBody))
	if err == nil || !strings.Contains(err.Error(), "not on the allow-list") {
		t.Fatalf("empty allow-list err = %v", err)
	}

	// The shell allow-list counts when shell launch is on.
	viaShell := WithLocalCLI(context.Background(), LocalCLIPolicy{
		Enabled: true, ShellEnabled: true, ShellAllow: []string{bin},
	})
	result, err := Chat(viaShell, "auggie", "sonnet4.6", "", []byte(chatBody))
	if err != nil || !strings.Contains(result.Text, "should-not-run") {
		t.Fatalf("shell allow-list result %+v err %v", result, err)
	}
}
