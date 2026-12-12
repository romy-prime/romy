package speech

import (
	"path/filepath"
	"testing"
)

func TestSpeechManagerStatusWhenUninstalled(t *testing.T) {
	tmp := t.TempDir()
	mgr := NewManager(filepath.Join(tmp, "runtimes"), filepath.Join(tmp, "models"))
	st := mgr.Status()
	if st.Installed {
		t.Fatalf("expected fresh speech manager Installed=false, got %+v", st)
	}
	if len(st.Voices) < 10 || len(st.WhisperModels) < 3 {
		t.Fatalf("expected default Kokoro voices and Whisper models, got %+v", st)
	}
}
