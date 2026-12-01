//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows

package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverCacheStagingSkipsLockedTrees(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, accountID, folder := newBodyTestFolder(t)
	id, err := db.InsertMessage(ctx, &Message{AccountID: accountID, FolderID: folder.ID, RemoteID: "1", BodyComplete: true})
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(db.AttachmentsDir(), accountSegment(accountID), messageSegment(id))
	writeTestFile(t, filepath.Join(live, "old.pdf"))
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, tree, err := db.stageMessageDirs(accountID, []int64{id})
	if err != nil || tree == nil {
		t.Fatalf("stage: %v %v", tree, err)
	}
	tx.Rollback()
	staged := filepath.Join(tree.path, accountSegment(accountID), messageSegment(id), "old.pdf")

	db.recoverCacheStaging(ctx)
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("locked staging tree touched: %v", err)
	}
	tree.keep()
	db.recoverCacheStaging(ctx)
	if _, err := os.Stat(filepath.Join(live, "old.pdf")); err != nil {
		t.Fatalf("released staging tree not recovered: %v", err)
	}
	if _, err := os.Stat(tree.path); !os.IsNotExist(err) {
		t.Errorf("released staging tree still there: %v", err)
	}
}
