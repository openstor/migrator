package main

import (
	"os"
	"strings"
	"testing"
)

func TestReadmeIntroductionListsAllPublicTargetPackages(t *testing.T) {
	for _, tc := range []struct {
		file  string
		begin string
		end   string
	}{
		{file: "README.md", begin: "OpenStor Migrator is an independent", end: "## Project identity"},
		{file: "README_zh_CN.md", begin: "OpenStor Migrator 是一个独立运行的迁移工具", end: "## 项目身份"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			start := strings.Index(text, tc.begin)
			stop := strings.Index(text, tc.end)
			if start < 0 || stop < 0 || stop <= start {
				t.Fatalf("introduction section boundaries not found in %s", tc.file)
			}
			intro := text[start:stop]
			for _, pkg := range []string{"pkg/osxl", "pkg/migration", "pkg/s3/checksum", "pkg/bucket/object/lock"} {
				if !strings.Contains(intro, pkg) {
					t.Errorf("%s introduction missing public package %s", tc.file, pkg)
				}
			}
		})
	}
}
