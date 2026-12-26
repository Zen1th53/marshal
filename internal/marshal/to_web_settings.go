package marshal

import (
	"context"

	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/web"
)

// settingsOfWeb is what the Web window's Settings need, answered by the settings
// branch.
func (r *root) settingsOfWeb() web.SettingsNeeds {
	hand := r.settings.As("Web window") // the history tells where a change was made
	return web.SettingsNeeds{
		Settings: func(ctx context.Context) ([]web.SettingGroup, error) {
			all, err := r.settings.List(ctx)
			return convert(all, func(g settings.Group) web.SettingGroup {
				return web.SettingGroup{Heading: g.Heading, Settings: convert(g.Settings, toWebSetting)}
			}), err
		},
		Set:      hand.Set,
		ShowItem: hand.ShowInStatusLine,
		MoveItem: hand.MoveInStatusLine,
		OnlyHere: hand.OnlyHere,
		Reset:    func(id string) error { return reset(hand, id) },
		History: func() ([]web.SettingPast, error) {
			return convert(r.settings.History(), func(p settings.Past) web.SettingPast {
				return web.SettingPast{At: p.At, Title: p.Title, Was: p.Was, Is: p.Is, By: p.By, OnlyHere: p.OnlyHere}
			}), nil
		},
		SetTestCommand: hand.SetTestCommand,
		Look: func(ctx context.Context) <-chan web.Look {
			return looks(ctx, r.settings, func(now settings.Values) web.Look {
				return web.Look{Appearance: now.Appearance, Navigation: now.Navigation, StatusLine: now.StatusLine}
			})
		},
	}
}

func toWebSetting(s settings.Setting) web.Setting {
	return web.Setting{
		ID: s.ID, Title: s.Title, Why: s.Why, Kind: toWebSettingKind[s.Kind], Words: s.Words, Default: s.Default,
		From: string(s.From), PerProject: s.PerProject, Note: s.Note, OwnText: s.OwnText,
		Parts: convert(s.Parts, func(p settings.Part) web.SettingPart {
			return web.SettingPart{Title: p.Title, About: p.About, Options: convert(p.Options, func(o settings.Option) web.SettingOption { return web.SettingOption(o) })}
		}),
		Items: convert(s.Items, func(i settings.Item) web.SettingItem { return web.SettingItem(i) }),
	}
}

var toWebSettingKind = map[settings.Kind]string{
	settings.KindChoice: web.SettingChoose,
	settings.KindOnOff:  web.SettingOnOff,
	settings.KindItems:  web.SettingItems,
}
