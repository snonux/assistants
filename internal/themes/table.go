// Package themes is the list of colour themes of the clients, as
// testdata/themes.json has it: the terminal client draws with it and
// the server knows from it which names a stored choice may have. A
// test compares the table with that file; change both together.
package themes

// Colors is one value per role, "#rrggbb".
type Colors struct {
	Background, Surface, Raised, Text, Muted, Border, Accent, AccentText, UserBubble, BotBubble, Code, Link, Success, Warning, Danger, Selection string
}

// Theme is one named theme. Base is "light" or "dark": what "system"
// may use it for.
type Theme struct {
	Name, Label, Base string
	Colors            Colors
}

// All is every theme, in the order the pickers show them.
var All = []Theme{
	{Name: "light", Label: "Light", Base: "light", Colors: Colors{Background: "#f6f7fb", Surface: "#ffffff", Raised: "#eef0f6", Text: "#1b1e27", Muted: "#646b7d", Border: "#dfe2ec", Accent: "#4f6bed", AccentText: "#ffffff", UserBubble: "#e6eaff", BotBubble: "#ffffff", Code: "#f0f2f8", Link: "#3d57d6", Success: "#1f7a3d", Warning: "#a15c00", Danger: "#b3261e", Selection: "#cfd8ff"}},
	{Name: "dark", Label: "Dark", Base: "dark", Colors: Colors{Background: "#14161c", Surface: "#1c1f28", Raised: "#252935", Text: "#e8eaf1", Muted: "#9aa1b4", Border: "#2f3442", Accent: "#4f6bed", AccentText: "#ffffff", UserBubble: "#2a3358", BotBubble: "#1c1f28", Code: "#12141a", Link: "#8fa2ff", Success: "#7bd89a", Warning: "#ffc866", Danger: "#ff8a80", Selection: "#34407a"}},
	{Name: "solarized-light", Label: "Solarized Light", Base: "light", Colors: Colors{Background: "#fdf6e3", Surface: "#eee8d5", Raised: "#e4ddc8", Text: "#073642", Muted: "#586e75", Border: "#d3cbb7", Accent: "#1b6497", AccentText: "#fdf6e3", UserBubble: "#e4ddc8", BotBubble: "#eee8d5", Code: "#eee8d5", Link: "#1b6497", Success: "#5f6e00", Warning: "#8f6b00", Danger: "#c4211e", Selection: "#d5e3df"}},
	{Name: "solarized-dark", Label: "Solarized Dark", Base: "dark", Colors: Colors{Background: "#002b36", Surface: "#073642", Raised: "#083a47", Text: "#93a1a1", Muted: "#839496", Border: "#17505e", Accent: "#2aa198", AccentText: "#002b36", UserBubble: "#083a47", BotBubble: "#073642", Code: "#00212b", Link: "#3aa6ea", Success: "#859900", Warning: "#b58900", Danger: "#e4605d", Selection: "#083a47"}},
	{Name: "cyber", Label: "Cyber", Base: "dark", Colors: Colors{Background: "#08060f", Surface: "#110d1f", Raised: "#1b1533", Text: "#e9e6ff", Muted: "#9a90c8", Border: "#34295f", Accent: "#00f0ff", AccentText: "#06121a", UserBubble: "#2b1150", BotBubble: "#110d1f", Code: "#05040a", Link: "#ff4fd8", Success: "#39ff88", Warning: "#ffe14a", Danger: "#ff5577", Selection: "#4a1d7a"}},
	{Name: "retro-future", Label: "Retro Future", Base: "dark", Colors: Colors{Background: "#1d1a16", Surface: "#28231d", Raised: "#342d24", Text: "#f3e3c3", Muted: "#b3a180", Border: "#4a3f31", Accent: "#f2a33a", AccentText: "#1d1a16", UserBubble: "#1f4a4a", BotBubble: "#28231d", Code: "#161310", Link: "#5cc8be", Success: "#9bc46a", Warning: "#f2c14e", Danger: "#f0765a", Selection: "#2b5e5c"}},
	{Name: "terminal-green", Label: "Terminal Green", Base: "dark", Colors: Colors{Background: "#020a04", Surface: "#06140a", Raised: "#0b2011", Text: "#4dff7a", Muted: "#2fae52", Border: "#14401f", Accent: "#7dffa0", AccentText: "#021006", UserBubble: "#0e3018", BotBubble: "#06140a", Code: "#010603", Link: "#a8ffbf", Success: "#4dff7a", Warning: "#d8ff5c", Danger: "#ff7a66", Selection: "#1a5a2b"}},
	{Name: "amber-crt", Label: "Amber CRT", Base: "dark", Colors: Colors{Background: "#0d0802", Surface: "#171005", Raised: "#22180a", Text: "#ffb72e", Muted: "#b98220", Border: "#4a3410", Accent: "#ffd070", AccentText: "#1a1002", UserBubble: "#33230a", BotBubble: "#171005", Code: "#080501", Link: "#ffe2a0", Success: "#c8e05a", Warning: "#ffe14a", Danger: "#ff7d5c", Selection: "#5c4012"}},
	{Name: "polar", Label: "Polar", Base: "dark", Colors: Colors{Background: "#2b303b", Surface: "#333a47", Raised: "#3d4555", Text: "#e6eaf2", Muted: "#aab4c6", Border: "#4c566a", Accent: "#8ac1d4", AccentText: "#1f2630", UserBubble: "#3f4f6b", BotBubble: "#333a47", Code: "#262b35", Link: "#8fc0e0", Success: "#a9c98f", Warning: "#ecd08f", Danger: "#e58f97", Selection: "#4a5a78"}},
	{Name: "ember", Label: "Ember", Base: "dark", Colors: Colors{Background: "#262220", Surface: "#302b28", Raised: "#3b3531", Text: "#eadfce", Muted: "#b0a392", Border: "#52493f", Accent: "#e89a5a", AccentText: "#231a12", UserBubble: "#4a3b33", BotBubble: "#302b28", Code: "#1f1c1a", Link: "#8fb8a8", Success: "#a9b665", Warning: "#e0b45c", Danger: "#ea7a6a", Selection: "#5a4638"}},
	{Name: "paper", Label: "Paper", Base: "light", Colors: Colors{Background: "#f4ecd8", Surface: "#fbf5e6", Raised: "#eadfc6", Text: "#3b2f20", Muted: "#75644d", Border: "#d9ccb0", Accent: "#8a4b1c", AccentText: "#fff8ea", UserBubble: "#eadfc6", BotBubble: "#fbf5e6", Code: "#efe5cd", Link: "#7a3e12", Success: "#4f6b23", Warning: "#8a5a00", Danger: "#a3271c", Selection: "#e2d2a8"}},
	{Name: "high-contrast-light", Label: "High Contrast Light", Base: "light", Colors: Colors{Background: "#ffffff", Surface: "#ffffff", Raised: "#f0f0f0", Text: "#000000", Muted: "#3a3a3a", Border: "#000000", Accent: "#0033cc", AccentText: "#ffffff", UserBubble: "#e3ebff", BotBubble: "#ffffff", Code: "#f0f0f0", Link: "#0033cc", Success: "#005a1e", Warning: "#6b3d00", Danger: "#a80000", Selection: "#ffe45c"}},
	{Name: "high-contrast-dark", Label: "High Contrast Dark", Base: "dark", Colors: Colors{Background: "#000000", Surface: "#000000", Raised: "#1a1a1a", Text: "#ffffff", Muted: "#d0d0d0", Border: "#ffffff", Accent: "#ffe45c", AccentText: "#000000", UserBubble: "#1a2a5c", BotBubble: "#000000", Code: "#101010", Link: "#7fd4ff", Success: "#6dff9a", Warning: "#ffe45c", Danger: "#ff8f8f", Selection: "#3b4fa8"}},
	{Name: "midnight", Label: "Midnight", Base: "dark", Colors: Colors{Background: "#000000", Surface: "#0a0a0c", Raised: "#15161a", Text: "#e4e6ee", Muted: "#8e94a6", Border: "#23252d", Accent: "#6f8cff", AccentText: "#05070f", UserBubble: "#17203f", BotBubble: "#0a0a0c", Code: "#050506", Link: "#8fa6ff", Success: "#6fd195", Warning: "#f0c060", Danger: "#ff8278", Selection: "#263566"}},
}
