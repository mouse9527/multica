// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).
//
// A workspace may set its own automatic-iteration thresholds in
// workspace.settings, one for Super Agent chats and one for other chats. A
// setting wins over the environment, which wins over the code default; a
// workspace that sets neither key behaves exactly as before. The settings are
// read each time a chat's context is checked, so a change applies from the
// next check on, without a restart.

package chatiterate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/util"
)

// Workspace settings keys of the thresholds, in estimated context tokens.
const (
	SettingSuperAgentThreshold = "chat_iterate_super_agent_tokens"
	SettingChatThreshold       = "chat_iterate_chat_tokens"
)

// The range a workspace setting must fall in, inclusive. Below the minimum a
// fresh Super Agent chat, which starts at tens of thousands of tokens, would
// iterate again almost at once; the maximum leaves room under the largest
// model context windows for the carryover and for the estimate being an
// average of the run's requests.
const (
	MinSettingThreshold int64 = 100_000
	MaxSettingThreshold int64 = 800_000
)

// settingKeys lists the threshold settings in a fixed order, for stable
// validation messages and logs.
var settingKeys = []string{SettingSuperAgentThreshold, SettingChatThreshold}

// errSettingRange describes a value outside what a setting accepts.
func errSettingRange(key string) error {
	return fmt.Errorf("%s must be a whole number of tokens from %d to %d, or null to use the default",
		key, MinSettingThreshold, MaxSettingThreshold)
}

// parseSettingThreshold reads one threshold setting. A missing key or a JSON
// null is unset; anything but a whole number within the range is an error.
func parseSettingThreshold(key string, raw json.RawMessage) (int64, bool, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, false, nil
	}
	// Decode into any rather than json.Number: unmarshalling into a
	// json.Number also accepts a JSON string holding a number ("300000").
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return 0, false, errSettingRange(key)
	}
	n, isNumber := decoded.(json.Number)
	if !isNumber {
		return 0, false, errSettingRange(key)
	}
	v, err := n.Int64()
	if err != nil || v < MinSettingThreshold || v > MaxSettingThreshold {
		return 0, false, errSettingRange(key)
	}
	return v, true, nil
}

// settingsObject decodes workspace settings into their keys. Settings that
// are not a JSON object have no threshold keys.
func settingsObject(settings []byte) map[string]json.RawMessage {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(settings, &obj); err != nil {
		return nil
	}
	return obj
}

// WithSettings returns base with the workspace's threshold settings applied.
// A key holding an invalid value is ignored, as if unset, and named in the
// second result so the caller can log it.
func WithSettings(base Thresholds, settings []byte) (Thresholds, []string) {
	obj := settingsObject(settings)
	out := base
	var invalid []string
	for _, key := range settingKeys {
		v, ok, err := parseSettingThreshold(key, obj[key])
		if err != nil {
			invalid = append(invalid, key)
			continue
		}
		if !ok {
			continue
		}
		switch key {
		case SettingSuperAgentThreshold:
			out.SuperAgent = v
		case SettingChatThreshold:
			out.Chat = v
		}
	}
	return out, invalid
}

// ValidateSettings checks the threshold keys of workspace settings about to be
// saved. A key may be missing or null (unset) or a whole number within the
// range. A value that is the same as the one already stored is accepted even
// when it is invalid, so a value written before this check existed does not
// block saving the workspace's other settings; stored may be nil.
func ValidateSettings(incoming, stored []byte) error {
	in := settingsObject(incoming)
	if in == nil {
		return nil
	}
	old := settingsObject(stored)
	for _, key := range settingKeys {
		raw, sent := in[key]
		if !sent {
			continue
		}
		if _, _, err := parseSettingThreshold(key, raw); err != nil {
			if prev, ok := old[key]; ok && sameJSON(prev, raw) {
				continue
			}
			return err
		}
	}
	return nil
}

func sameJSON(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// thresholdFor returns the threshold of a chat in a workspace: the
// workspace's setting when it has a valid one, else the Service's thresholds
// (environment, then code default).
func (s *Service) thresholdFor(ctx context.Context, workspaceID pgtype.UUID, superAgent bool) (int64, error) {
	var settings []byte
	err := s.DB.QueryRow(ctx, `SELECT settings FROM workspace WHERE id = $1`, workspaceID).Scan(&settings)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.Thresholds.For(superAgent), nil
	}
	if err != nil {
		return 0, fmt.Errorf("load workspace settings: %w", err)
	}
	thresholds, invalid := WithSettings(s.Thresholds, settings)
	if len(invalid) > 0 {
		slog.Warn("chat iteration: ignoring invalid workspace threshold settings",
			"workspace_id", util.UUIDToString(workspaceID), "keys", invalid,
			"min", MinSettingThreshold, "max", MaxSettingThreshold)
	}
	return thresholds.For(superAgent), nil
}
