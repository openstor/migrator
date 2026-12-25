// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/openstor/openstor/pkg/migration"
)

func targetServerConfigKeys() map[string]map[string]bool {
	return map[string]map[string]bool{
		"credentials": {"access_key": true, "secret_key": true},
		"region":      {"name": true},
		"api": {
			"requests_max": true, "requests_deadline": true, "cluster_deadline": true,
			"cors_allow_origin": true, "remote_transport_deadline": true, "list_quorum": true,
			"extend_list_cache_life": true, "replication_workers": true,
		},
		"storage_class":   {"standard": true, "rrs": true, "dma": true},
		"compression":     {"enable": true, "allow_encryption": true, "extensions": true, "mime_types": true},
		"identity_openid": {"config_url": true, "client_id": true, "claim_name": true, "claim_prefix": true, "scopes": true, "jwks_url": true},
		"scanner":         {"delay": true, "max_wait": true, "cycle": true},
		"heal":            {"bitrotscan": true, "max_sleep": true, "max_io": true},
		"logger_webhook":  {"enable": true, "endpoint": true, "auth_token": true},
		"audit_webhook":   {"enable": true, "endpoint": true, "auth_token": true, "client_cert": true, "client_key": true},
		"notify_webhook":  {"enable": true, "endpoint": true, "auth_token": true, "queue_limit": true, "queue_dir": true, "client_cert": true, "client_key": true},
	}
}

func sourceConfigValueIsDefault(defaults map[string]map[string]map[string]string, subSys, target, key, value string) bool {
	if d, ok := defaults[subSys][target]; ok {
		if dv, ok := d[key]; ok {
			return dv == value
		}
	}
	return value == ""
}

func convertSourceServerConfig(data []byte) ([]byte, error) {
	var raw map[string]map[string][]migration.ServerConfigKV
	if err := decodeStrictJSON(data, &raw); err != nil {
		return nil, fmt.Errorf("source server config: %w", err)
	}
	allowedKeys := targetServerConfigKeys()
	defaults := minioDefaultConfig()
	out := make(migration.ServerConfig)
	for subSys, targets := range raw {
		targetKeys, supported := allowedKeys[subSys]
		if !supported {
			for target, kvs := range targets {
				for _, kv := range kvs {
					if !sourceConfigValueIsDefault(defaults, subSys, target, kv.Key, kv.Value) {
						return nil, fmt.Errorf("unsupported active server config setting %s.%s.%s", subSys, target, kv.Key)
					}
				}
			}
			continue
		}
		for target, kvs := range targets {
			var kept []migration.ServerConfigKV
			for _, kv := range kvs {
				if sourceConfigValueIsDefault(defaults, subSys, target, kv.Key, kv.Value) {
					continue
				}
				if targetKeys[kv.Key] {
					kept = append(kept, kv)
					continue
				}
				return nil, fmt.Errorf("unsupported active server config key %s.%s.%s", subSys, target, kv.Key)
			}
			if len(kept) == 0 {
				continue
			}
			if out[subSys] == nil {
				out[subSys] = make(map[string][]migration.ServerConfigKV)
			}
			out[subSys][target] = kept
		}
	}
	// Always emit the target server config document, even when it is empty,
	// so target startup reads migrated state instead of treating the backend as
	// freshly initialized.
	return migration.EncodeServerConfig(out)
}

// decodeServerConfigMap is used by tests to inspect emitted JSON without
// depending on target internal types.
func decodeServerConfigMap(data []byte) (map[string]map[string][]migration.ServerConfigKV, error) {
	var out map[string]map[string][]migration.ServerConfigKV
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errors.New("empty server config")
	}
	return out, nil
}
