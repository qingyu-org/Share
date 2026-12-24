package config

import "testing"

func TestRedisEnvOverridesWinWithoutReplacingStoredValue(t *testing.T) {
	settings := NewSettings(map[string]any{"redis_url": "redis://db.example:6379/0", "redis_enabled": 0})
	settings.SetEnvOverrides(map[string]any{"redis_url": "redis://env.example:6379/1", "redis_enabled": 1})
	if got := settings.String("redis_url"); got != "redis://env.example:6379/1" {
		t.Fatalf("redis_url = %q, want env override", got)
	}
	if !settings.Bool("redis_enabled") {
		t.Fatal("redis_enabled env override was not applied")
	}
	if got, _ := settings.StoredValue("redis_url"); got != "redis://db.example:6379/0" {
		t.Fatalf("StoredValue(redis_url) = %v, want persisted URL", got)
	}
	stored := settings.StoredAll()
	if got := stored["redis_url"]; got != "redis://db.example:6379/0" {
		t.Fatalf("StoredAll(redis_url) = %v, want persisted URL", got)
	}
	if got := stored["redis_enabled"]; got != 0 {
		t.Fatalf("StoredAll(redis_enabled) = %v, want stored 0", got)
	}
	settings.Replace(map[string]any{"redis_url": "redis://new.example:6379/2"})
	if got := settings.String("redis_url"); got != "redis://env.example:6379/1" {
		t.Fatalf("redis_url after Replace = %q, want env override", got)
	}
	if got, _ := settings.StoredValue("redis_url"); got != "redis://new.example:6379/2" {
		t.Fatalf("StoredValue after Replace = %v, want new persisted URL", got)
	}
}

func TestLogRetentionDefaultIsNinetyDays(t *testing.T) {
	settings := NewSettings(nil)
	if got := settings.Int("log_retention_days"); got != 90 {
		t.Fatalf("default log_retention_days = %d, want 90", got)
	}
	// An explicit stored value must be preserved on upgrade.
	upgraded := NewSettings(map[string]any{"log_retention_days": 30})
	if got := upgraded.Int("log_retention_days"); got != 30 {
		t.Fatalf("explicit log_retention_days = %d, want 30", got)
	}
}
