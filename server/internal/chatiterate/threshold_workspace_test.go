// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).

package chatiterate

import (
	"reflect"
	"strings"
	"testing"
)

func TestWithSettings(t *testing.T) {
	base := Thresholds{SuperAgent: DefaultSuperAgentThreshold, Chat: DefaultChatThreshold}
	for _, tc := range []struct {
		name     string
		settings string
		want     Thresholds
		invalid  []string
	}{
		{"no settings", ``, base, nil},
		{"empty object", `{}`, base, nil},
		{"not an object", `[1, 2]`, base, nil},
		{"other keys only", `{"pr_merge_status": "done", "co_authored_by_enabled": false}`, base, nil},
		{"both null", `{"chat_iterate_super_agent_tokens": null, "chat_iterate_chat_tokens": null}`, base, nil},
		{"Super Agent only", `{"chat_iterate_super_agent_tokens": 200000}`, Thresholds{SuperAgent: 200_000, Chat: DefaultChatThreshold}, nil},
		{"chat only", `{"chat_iterate_chat_tokens": 500000}`, Thresholds{SuperAgent: DefaultSuperAgentThreshold, Chat: 500_000}, nil},
		{"both, at the bounds", `{"chat_iterate_super_agent_tokens": 100000, "chat_iterate_chat_tokens": 800000}`, Thresholds{SuperAgent: 100_000, Chat: 800_000}, nil},
		{"below the minimum", `{"chat_iterate_super_agent_tokens": 99999, "chat_iterate_chat_tokens": 250000}`,
			Thresholds{SuperAgent: DefaultSuperAgentThreshold, Chat: 250_000}, []string{SettingSuperAgentThreshold}},
		{"above the maximum", `{"chat_iterate_chat_tokens": 800001}`, base, []string{SettingChatThreshold}},
		{"wrong types", `{"chat_iterate_super_agent_tokens": "300000", "chat_iterate_chat_tokens": true}`,
			base, []string{SettingSuperAgentThreshold, SettingChatThreshold}},
		{"fraction", `{"chat_iterate_chat_tokens": 300000.5}`, base, []string{SettingChatThreshold}},
		{"numeric string", `{"chat_iterate_chat_tokens": "500000"}`, base, []string{SettingChatThreshold}},
		{"negative", `{"chat_iterate_chat_tokens": -300000}`, base, []string{SettingChatThreshold}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, invalid := WithSettings(base, []byte(tc.settings))
			if got != tc.want {
				t.Errorf("thresholds = %+v, want %+v", got, tc.want)
			}
			if !reflect.DeepEqual(invalid, tc.invalid) {
				t.Errorf("invalid keys = %v, want %v", invalid, tc.invalid)
			}
		})
	}
}

// A workspace setting wins over the environment; an unset or invalid one
// falls back to it.
func TestWithSettingsOverEnvironment(t *testing.T) {
	t.Setenv(EnvSuperAgentThreshold, "250000")
	t.Setenv(EnvChatThreshold, "350000")
	env := ThresholdsFromEnv()
	got, _ := WithSettings(env, []byte(`{"chat_iterate_super_agent_tokens": 150000, "chat_iterate_chat_tokens": 5}`))
	if want := (Thresholds{SuperAgent: 150_000, Chat: 350_000}); got != want {
		t.Fatalf("thresholds = %+v, want %+v", got, want)
	}
}

func TestValidateSettings(t *testing.T) {
	for _, tc := range []struct {
		name, incoming, stored string
		wantErr                string
	}{
		{"no threshold keys", `{"pr_merge_status": "done"}`, ``, ""},
		{"not an object", `null`, ``, ""},
		{"valid values", `{"chat_iterate_super_agent_tokens": 100000, "chat_iterate_chat_tokens": 800000}`, ``, ""},
		{"null clears", `{"chat_iterate_super_agent_tokens": null}`, ``, ""},
		{"below the minimum", `{"chat_iterate_super_agent_tokens": 50000}`, ``, SettingSuperAgentThreshold},
		{"above the maximum", `{"chat_iterate_chat_tokens": 900000}`, ``, SettingChatThreshold},
		{"string", `{"chat_iterate_chat_tokens": "300000"}`, ``, SettingChatThreshold},
		{"exponent", `{"chat_iterate_chat_tokens": 3e5}`, ``, SettingChatThreshold},
		{"array", `{"chat_iterate_chat_tokens": [300000]}`, ``, SettingChatThreshold},
		{"object", `{"chat_iterate_super_agent_tokens": {"value": 300000}}`, ``, SettingSuperAgentThreshold},
		{"fraction", `{"chat_iterate_chat_tokens": 300000.5}`, ``, SettingChatThreshold},
		{"stored invalid value echoed back", `{"chat_iterate_chat_tokens": 5, "pr_merge_status": "done"}`, `{"chat_iterate_chat_tokens": 5}`, ""},
		{"stored invalid value changed to another invalid one", `{"chat_iterate_chat_tokens": 6}`, `{"chat_iterate_chat_tokens": 5}`, SettingChatThreshold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stored []byte
			if tc.stored != "" {
				stored = []byte(tc.stored)
			}
			err := ValidateSettings([]byte(tc.incoming), stored)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "100000 to 800000") {
				t.Fatalf("error = %v, want one naming %s and the range", err, tc.wantErr)
			}
		})
	}
}
