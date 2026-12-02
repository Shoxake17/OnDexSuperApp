package storage

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ModuleSchemas (Go) va 0084 migratsiyasi (SQL) bir xil ro'yxatni aytishi
// shart: biri o'zgarib, ikkinchisi unutilsa, jadval topilmay qoladi.
func TestModuleSchemasMatchMigration(t *testing.T) {
	raw, err := MigrationSQL("0084_module_schemas.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(raw)
	var created []string
	for _, m := range regexp.MustCompile(`CREATE SCHEMA IF NOT EXISTS (\w+);`).FindAllStringSubmatch(sql, -1) {
		created = append(created, m[1])
	}
	if !slices.Equal(created, ModuleSchemas) {
		t.Fatalf("0084 sxemalari %v, ModuleSchemas %v", created, ModuleSchemas)
	}
	if !strings.Contains(sql, "SET search_path TO "+SearchPath()+"'") {
		t.Fatalf("0084 dagi ALTER DATABASE search_path SearchPath() bilan bir xil emas: %s", SearchPath())
	}
	if !strings.HasSuffix(SearchPath(), ", public") {
		t.Fatal("public oxirida bo'lishi shart (moslik view'lari jadvaldan keyin)")
	}
}

// 0084 dan keyingi migratsiyalar jadval nomini SXEMA bilan yozadi. Sababi:
// search_path'da modul sxemalari birinchi - nomsiz `CREATE TABLE x` jadvalni
// tasodifiy (birinchi) modul sxemasida yaratib qo'yardi.
func TestNewMigrationsQualifyTables(t *testing.T) {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	bare := regexp.MustCompile(`(?i)\b(CREATE TABLE(?: IF NOT EXISTS)?|ALTER TABLE(?: IF EXISTS)?|CREATE (?:UNIQUE )?INDEX(?: CONCURRENTLY)?(?: IF NOT EXISTS)? \w+ ON)\s+(\w+)\s*[\s(]`)
	for _, e := range entries {
		n, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil || n <= 84 {
			continue
		}
		raw, _ := MigrationSQL(e.Name())
		for _, m := range bare.FindAllStringSubmatch(string(raw), -1) {
			t.Errorf("%s: %q - jadval sxemasiz (masalan identity.%s deb yozing)", e.Name(), strings.TrimSpace(m[0]), m[2])
		}
	}
}
