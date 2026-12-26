package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// settingsOfTerminal is what the settings page of the terminal window needs,
// answered by the settings branch.
func (r *root) settingsOfTerminal() terminal.Settings {
	hand := r.settings.As("Terminal window") // the history tells where a change was made
	return terminal.Settings{
		List: func(ctx context.Context) ([]terminal.SettingGroup, error) {
			all, err := r.settings.List(ctx)
			return convert(all, func(g settings.Group) terminal.SettingGroup {
				return terminal.SettingGroup{Heading: g.Heading, Settings: convert(g.Settings, toTerminalSetting)}
			}), err
		},
		Set:      hand.Set,
		ShowItem: hand.ShowInStatusLine,
		MoveItem: hand.MoveInStatusLine,
		OnlyHere: hand.OnlyHere,
		Reset:    func(id string) error { return reset(hand, id) },
		Look: func(ctx context.Context) <-chan terminal.Look {
			return looks(ctx, r.settings, func(now settings.Values) terminal.Look {
				return terminal.Look{Appearance: now.Appearance, StatusLine: now.StatusLine, Still: !now.Movement, NoNotices: !now.Notices}
			})
		},
	}
}

func toTerminalSetting(s settings.Setting) terminal.Setting {
	return terminal.Setting{
		ID: s.ID, Title: s.Title, Why: s.Why, Kind: toTerminalSettingKind[s.Kind], Words: s.Words, Default: s.Default,
		Here: s.From == settings.FromProject, PerProject: s.PerProject, Note: s.Note,
		Parts: convert(s.Parts, func(p settings.Part) terminal.SettingPart {
			return terminal.SettingPart{Title: p.Title, About: p.About, Options: convert(p.Options, func(o settings.Option) terminal.SettingOption { return terminal.SettingOption(o) })}
		}),
		Items: convert(s.Items, func(i settings.Item) terminal.SettingItem { return terminal.SettingItem(i) }),
	}
}

var toTerminalSettingKind = map[settings.Kind]terminal.SettingKind{
	settings.KindChoice: terminal.SettingChoice,
	settings.KindOnOff:  terminal.SettingOnOff,
	settings.KindItems:  terminal.SettingItems,
}
