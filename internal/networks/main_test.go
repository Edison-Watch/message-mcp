package networks

import (
	"os"
	"testing"
	"time"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
)

// Wait for sign-in windows to delete their profiles before exiting.
func TestMain(m *testing.M) {
	code := m.Run()
	browserlogin.CloseAll(30 * time.Second)
	os.Exit(code)
}
