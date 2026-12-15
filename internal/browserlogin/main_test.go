package browserlogin

import (
	"os"
	"testing"
	"time"
)

// A session's profile is deleted just after its result is ready; wait for
// that before the test binary exits, or the profiles are left in TMPDIR.
func TestMain(m *testing.M) {
	code := m.Run()
	CloseAll(30 * time.Second)
	os.Exit(code)
}
