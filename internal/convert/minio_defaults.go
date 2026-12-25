// SPDX-License-Identifier: AGPL-3.0-only
// MinIO-derived AGPLv3 material: format/signature/default definitions adapted from
// MinIO, Inc. (https://github.com/minio/minio),
// commit 7aac2a2c5b7c882e68c1ce017d8256be2feea27f, GNU AGPLv3.
package convert

// minioDefaultConfig is captured from the pinned MinIO main format/config
// generator so unsupported defaults can be distinguished from active settings.
func minioDefaultConfig() map[string]map[string]map[string]string {
	return map[string]map[string]map[string]string{
		"api": {
			"_": {
				"requests_max":                   "0",
				"cluster_deadline":               "10s",
				"cors_allow_origin":              "*",
				"remote_transport_deadline":      "2h",
				"list_quorum":                    "strict",
				"replication_priority":           "auto",
				"replication_max_workers":        "500",
				"replication_max_lrg_workers":    "10",
				"transition_workers":             "100",
				"stale_uploads_cleanup_interval": "6h",
				"stale_uploads_expiry":           "24h",
				"delete_cleanup_interval":        "5m",
				"disable_odirect":                "",
				"odirect":                        "on",
				"gzip_objects":                   "off",
				"root_access":                    "on",
				"sync_events":                    "off",
				"object_max_versions":            "9223372036854775807",
			},
		},
		"audit_kafka": {
			"_": {
				"enable":          "off",
				"topic":           "",
				"brokers":         "",
				"sasl_username":   "",
				"sasl_password":   "",
				"sasl_mechanism":  "plain",
				"client_tls_cert": "",
				"client_tls_key":  "",
				"tls_client_auth": "0",
				"sasl":            "off",
				"tls":             "off",
				"tls_skip_verify": "off",
				"version":         "",
				"queue_size":      "100000",
				"queue_dir":       "",
			},
		},
		"audit_webhook": {
			"_": {
				"enable":         "off",
				"endpoint":       "",
				"auth_token":     "",
				"client_cert":    "",
				"client_key":     "",
				"batch_size":     "1",
				"queue_size":     "100000",
				"queue_dir":      "",
				"max_retry":      "0",
				"retry_interval": "3s",
				"http_timeout":   "5s",
			},
		},
		"batch": {
			"_": {
				"replication_workers_wait": "0ms",
				"keyrotation_workers_wait": "0ms",
				"expiration_workers_wait":  "0ms",
			},
		},
		"browser": {
			"_": {
				"csp_policy":              "default-src 'self' 'unsafe-eval' 'unsafe-inline'; script-src 'self' https://unpkg.com;  connect-src 'self' https://unpkg.com;",
				"hsts_seconds":            "0",
				"hsts_include_subdomains": "off",
				"hsts_preload":            "off",
				"referrer_policy":         "strict-origin-when-cross-origin",
			},
		},
		"cache": {
			"_": {},
		},
		"callhome": {
			"_": {
				"enable":    "off",
				"frequency": "24h",
			},
		},
		"compression": {
			"_": {
				"enable":           "off",
				"allow_encryption": "off",
				"extensions":       ".txt,.log,.csv,.json,.tar,.xml,.bin",
				"mime_types":       "text/*,application/json,application/xml,binary/octet-stream",
			},
		},
		"crawler": {
			"_": {},
		},
		"credentials": {
			"_": {},
		},
		"drive": {
			"_": {
				"max_timeout": "30s",
			},
		},
		"etcd": {
			"_": {
				"endpoints":       "",
				"path_prefix":     "",
				"coredns_path":    "/skydns",
				"client_cert":     "",
				"client_cert_key": "",
			},
		},
		"heal": {
			"_": {
				"bitrotscan":    "off",
				"max_sleep":     "250ms",
				"max_io":        "100",
				"drive_workers": "",
			},
		},
		"identity_ldap": {
			"_": {
				"enable":                 "",
				"server_addr":            "",
				"srv_record_name":        "",
				"user_dn_search_base_dn": "",
				"user_dn_search_filter":  "",
				"user_dn_attributes":     "",
				"group_search_filter":    "",
				"group_search_base_dn":   "",
				"tls_skip_verify":        "off",
				"server_insecure":        "off",
				"server_starttls":        "off",
				"lookup_bind_dn":         "",
				"lookup_bind_password":   "",
			},
		},
		"identity_openid": {
			"_": {
				"enable":               "",
				"display_name":         "",
				"config_url":           "",
				"client_id":            "",
				"client_secret":        "",
				"claim_name":           "policy",
				"claim_userinfo":       "",
				"role_policy":          "",
				"claim_prefix":         "",
				"redirect_uri":         "",
				"redirect_uri_dynamic": "off",
				"scopes":               "",
				"vendor":               "",
				"keycloak_realm":       "",
				"keycloak_admin_url":   "",
				"user_readable_claim":  "",
				"user_id_claim":        "",
			},
		},
		"identity_plugin": {
			"_": {
				"url":         "",
				"auth_token":  "",
				"role_policy": "",
				"role_id":     "",
			},
		},
		"identity_tls": {
			"_": {
				"skip_verify": "off",
			},
		},
		"ilm": {
			"_": {
				"transition_workers": "100",
				"expiration_workers": "100",
			},
		},
		"lambda_webhook": {
			"_": {
				"enable":      "off",
				"endpoint":    "",
				"auth_token":  "",
				"client_cert": "",
				"client_key":  "",
			},
		},
		"logger_webhook": {
			"_": {
				"enable":         "off",
				"endpoint":       "",
				"auth_token":     "",
				"client_cert":    "",
				"client_key":     "",
				"proxy":          "",
				"batch_size":     "1",
				"queue_size":     "100000",
				"queue_dir":      "",
				"max_retry":      "0",
				"retry_interval": "3s",
				"http_timeout":   "5s",
			},
		},
		"notify_amqp": {
			"_": {
				"enable":             "off",
				"url":                "",
				"exchange":           "",
				"exchange_type":      "",
				"routing_key":        "",
				"mandatory":          "off",
				"durable":            "off",
				"no_wait":            "off",
				"internal":           "off",
				"auto_deleted":       "off",
				"delivery_mode":      "0",
				"publisher_confirms": "off",
				"queue_limit":        "0",
				"queue_dir":          "",
			},
		},
		"notify_elasticsearch": {
			"_": {
				"enable":      "off",
				"url":         "",
				"format":      "namespace",
				"index":       "",
				"queue_dir":   "",
				"queue_limit": "0",
				"username":    "",
				"password":    "",
			},
		},
		"notify_kafka": {
			"_": {
				"enable":               "off",
				"topic":                "",
				"brokers":              "",
				"sasl_username":        "",
				"sasl_password":        "",
				"sasl_mechanism":       "plain",
				"client_tls_cert":      "",
				"client_tls_key":       "",
				"tls_client_auth":      "0",
				"sasl":                 "off",
				"tls":                  "off",
				"tls_skip_verify":      "off",
				"queue_limit":          "0",
				"queue_dir":            "",
				"version":              "",
				"batch_size":           "0",
				"batch_commit_timeout": "0s",
				"compression_codec":    "",
				"compression_level":    "",
			},
		},
		"notify_mqtt": {
			"_": {
				"enable":              "off",
				"broker":              "",
				"topic":               "",
				"password":            "",
				"username":            "",
				"qos":                 "0",
				"keep_alive_interval": "0s",
				"reconnect_interval":  "0s",
				"queue_dir":           "",
				"queue_limit":         "0",
			},
		},
		"notify_mysql": {
			"_": {
				"enable":               "off",
				"format":               "namespace",
				"dsn_string":           "",
				"table":                "",
				"queue_dir":            "",
				"queue_limit":          "0",
				"max_open_connections": "2",
			},
		},
		"notify_nats": {
			"_": {
				"enable":                           "off",
				"address":                          "",
				"subject":                          "",
				"username":                         "",
				"password":                         "",
				"token":                            "",
				"tls":                              "off",
				"tls_skip_verify":                  "off",
				"cert_authority":                   "",
				"client_cert":                      "",
				"client_key":                       "",
				"ping_interval":                    "0",
				"jetstream":                        "off",
				"streaming":                        "off",
				"streaming_async":                  "off",
				"streaming_max_pub_acks_in_flight": "0",
				"streaming_cluster_id":             "",
				"queue_dir":                        "",
				"queue_limit":                      "0",
			},
		},
		"notify_nsq": {
			"_": {
				"enable":          "off",
				"nsqd_address":    "",
				"topic":           "",
				"tls":             "off",
				"tls_skip_verify": "off",
				"queue_dir":       "",
				"queue_limit":     "0",
			},
		},
		"notify_postgres": {
			"_": {
				"enable":               "off",
				"format":               "namespace",
				"connection_string":    "",
				"table":                "",
				"queue_dir":            "",
				"queue_limit":          "0",
				"max_open_connections": "2",
			},
		},
		"notify_redis": {
			"_": {
				"enable":      "off",
				"format":      "namespace",
				"address":     "",
				"key":         "",
				"password":    "",
				"user":        "",
				"queue_dir":   "",
				"queue_limit": "0",
			},
		},
		"notify_webhook": {
			"_": {
				"enable":      "off",
				"endpoint":    "",
				"auth_token":  "",
				"queue_limit": "0",
				"queue_dir":   "",
				"client_cert": "",
				"client_key":  "",
			},
		},
		"policy_opa": {
			"_": {
				"url":        "",
				"auth_token": "",
			},
		},
		"policy_plugin": {
			"_": {
				"url":          "",
				"auth_token":   "",
				"enable_http2": "off",
			},
		},
		"region": {
			"_": {
				"name": "",
			},
		},
		"scanner": {
			"_": {
				"speed":                 "default",
				"idle_speed":            "",
				"alert_excess_versions": "100",
				"alert_excess_folders":  "50000",
				"delay":                 "",
				"max_wait":              "",
				"cycle":                 "",
			},
		},
		"site": {
			"_": {
				"name":   "",
				"region": "",
			},
		},
		"storage_class": {
			"_": {
				"standard":     "",
				"rrs":          "EC:1",
				"optimize":     "availability",
				"inline_block": "",
			},
		},
		"subnet": {
			"_": {
				"license": "",
				"api_key": "",
				"proxy":   "",
			},
		},
	}
}
