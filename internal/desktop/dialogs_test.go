package desktop

import (
	"errors"
	"testing"
)

func TestBrowserFileDialogsFailExplicitly(t *testing.T) {
	a := &App{webMode: true}

	if _, err := a.openFileDialog(openDialogOptions{}); !errors.Is(err, errBrowserFileDialogUnavailable) {
		t.Fatalf("openFileDialog error = %v, want %v", err, errBrowserFileDialogUnavailable)
	}
	if _, err := a.openMultipleFilesDialog(openDialogOptions{}); !errors.Is(err, errBrowserFileDialogUnavailable) {
		t.Fatalf("openMultipleFilesDialog error = %v, want %v", err, errBrowserFileDialogUnavailable)
	}
	if _, err := a.openDirectoryDialog(openDialogOptions{}); !errors.Is(err, errBrowserFileDialogUnavailable) {
		t.Fatalf("openDirectoryDialog error = %v, want %v", err, errBrowserFileDialogUnavailable)
	}
	if _, err := a.saveFileDialog(saveDialogOptions{}); !errors.Is(err, errBrowserFileDialogUnavailable) {
		t.Fatalf("saveFileDialog error = %v, want %v", err, errBrowserFileDialogUnavailable)
	}
	if err := a.OpenAttachmentFile(1, 1); !errors.Is(err, errBrowserOpenAttachmentUnavailable) {
		t.Fatalf("OpenAttachmentFile error = %v, want %v", err, errBrowserOpenAttachmentUnavailable)
	}
}
