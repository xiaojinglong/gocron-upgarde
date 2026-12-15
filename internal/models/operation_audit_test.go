package models

import "testing"

func TestOperationAuditSchemaUsesIDCursor(t *testing.T) {
	db := storageTestDB(t)
	t.Cleanup(func() { db.DropTables(&OperationAudit{}) })
	for range 2 {
		if err := (&Migration{}).EnsureOperationAuditSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []*OperationAudit{
		{Actor: "signed_api", Action: "enable", Resource: "task", ResourceID: 1, Outcome: "success"},
		{Actor: "admin", ActorID: 2, Action: "disable", Resource: "task", ResourceID: 7, Outcome: "failure"},
	} {
		if _, err := db.Insert(entry); err != nil {
			t.Fatal(err)
		}
	}
	page, err := ListOperationAudit(db, 0, 1)
	if err != nil || len(page) != 1 || page[0].ActorID != 2 || page[0].ResourceID != 7 || page[0].Created.IsZero() {
		t.Fatalf("first page: %+v, %v", page, err)
	}
	page, err = ListOperationAudit(db, page[0].ID, 1)
	if err != nil || len(page) != 1 || page[0].Actor != "signed_api" {
		t.Fatalf("second page: %+v, %v", page, err)
	}
}

func TestOperationAuditSchemaPreservesLegacyAcronymColumns(t *testing.T) {
	db := storageTestDB(t)
	t.Cleanup(func() { db.DropTables(&OperationAudit{}) })
	type legacyOperationAudit struct {
		ID         int64  `xorm:"'i_d' bigint pk autoincr"`
		ActorID    int    `xorm:"'actor_i_d' int notnull default 0"`
		ResourceID int64  `xorm:"'resource_i_d' bigint notnull default 0"`
		Actor      string `xorm:"varchar(32) notnull"`
		Action     string `xorm:"varchar(32) notnull"`
		Resource   string `xorm:"varchar(32) notnull"`
		Outcome    string `xorm:"varchar(8) notnull"`
		Created    string `xorm:"datetime notnull"`
	}
	table := db.TableName(&OperationAudit{})
	if err := db.Table(table).CreateTable(&legacyOperationAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table(table).Insert(&legacyOperationAudit{Actor: "admin", ActorID: 12, ResourceID: 25, Action: "save", Resource: "task", Outcome: "success", Created: "2026-12-14 00:00:00"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := (&Migration{}).EnsureOperationAuditSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	entry := &OperationAudit{Actor: "second", Action: "save", Resource: "task", Outcome: "success"}
	if _, err := db.Insert(entry); err != nil {
		t.Fatal(err)
	}
	page, err := ListOperationAudit(db, 0, 2)
	if err != nil || len(page) != 2 || page[0].ID <= page[1].ID || page[1].Actor != "admin" || page[1].ActorID != 12 || page[1].ResourceID != 25 {
		t.Fatalf("legacy audit history and autoincrement must be preserved: %+v, %v", page, err)
	}
}
