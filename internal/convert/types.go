// SPDX-License-Identifier: AGPL-3.0-only

package convert

import "github.com/openstor/migrator/internal/source/xl2"

type Drive struct {
	Index int
	UUID  string
	Root  string
}

type FileEntry struct {
	RelPath string
	Size    int64
	Mode    uint32
	SHA256  string
}

type DriveInventory struct {
	Files map[string]FileEntry
}

type SystemDoc struct {
	Key     string
	Data    []byte
	ModTime int64 // UnixNano
	Kind    string
}

type OmittedDerived struct {
	Key    string
	Reason string
}

type DrivePlan struct {
	Drive       Drive
	ObjectMeta  map[string][]byte // relative path including bucket/object/xl.meta -> target bytes
	SystemFiles map[string][]byte // relative path including .openstor.sys/... -> target bytes
	FormatJSON  []byte
}

type Manifest struct {
	DeploymentID     string               `json:"deployment_id"`
	DistributionAlgo string               `json:"distribution_algo"`
	Drives           []ManifestDrive      `json:"drives"`
	Objects          int                  `json:"objects"`
	SystemDocuments  int                  `json:"system_documents"`
	OmittedDerived   []OmittedDerived     `json:"omitted_derived,omitempty"`
	SourceHashes     [4]map[string]string `json:"source_hashes"`
	TargetHashes     [4]map[string]string `json:"target_hashes"`
	SourceStats      map[string]int       `json:"source_stats,omitempty"`
	Notes            []string             `json:"notes,omitempty"`
}

type ManifestDrive struct {
	Index int    `json:"index"`
	UUID  string `json:"uuid"`
	Root  string `json:"root"`
}

type Plan struct {
	Drives    []DrivePlan
	Format    []byte
	Manifest  Manifest
	Inventory []DriveInventory
}

type objectConversion struct {
	driveIndex int
	relPath    string
	meta       *xl2.Meta
}
