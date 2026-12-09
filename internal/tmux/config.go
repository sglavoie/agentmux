package tmux

import (
	"strconv"

	"github.com/sglavoie/agentmux/internal/keybindings"
)

// Config is the whole configuration of the private server. The server is
// started with `-f` this file, so tmux reads neither /etc/tmux.conf nor any
// personal ~/.tmux.conf or $XDG_CONFIG_HOME/tmux/tmux.conf.
var Config = configHead + keybindings.TmuxConfig() + configTail

const configHead = `# Written by AgentMux; changes are overwritten. This private server never
# reads a personal tmux configuration.

# Agents receive every key: there is no prefix, so ctrl+b and friends reach
# the program instead of tmux.
set -g prefix None
set -g prefix2 None
unbind-key -a -T prefix

# F12 detaches the viewing client, which is how an attached terminal gets back
# to whatever attached it. The agent keeps running. The other function keys
# are bound further down; everything else reaches the agent.
bind-key -n F12 detach-client

# Forward modified keys (shift+enter, ctrl+enter, alt+arrows) in the form the
# pane program asked for, rather than collapsing them to legacy bytes.
set -s extended-keys on
set -s extended-keys-format csi-u
# An indexed entry, not an append: the configuration is sourced again at every
# attach, and that must not grow the list.
set -s terminal-features[20] 'xterm-ghostty:extkeys:RGB:clipboard:focus:sync:hyperlinks'
set -s escape-time 10
set -s focus-events on
set -s set-clipboard on

set -g default-terminal tmux-256color
set -g history-limit 50000
set -g mouse on
set -g base-index 0
set -g window-size latest

# What a session shows about itself is rendered by the AgentMux daemon into
# @amx_status (state icon and title) and @amx_status_color on the agent's
# pane; nothing here decides it. The outer terminal's title is that text, so
# its tab shows the session title. The one-line status shows the same text on
# the session's color; it is off unless the terminal that attaches asks for it
# (amx attach turns it on for a plain terminal and off for the desktop
# workspace, which lists every session itself). It is a view of the session,
# never a session: nothing is bound on it and it takes no key.
set -g set-titles on
set -g set-titles-string '#{?@amx_status,#{@amx_status},Agent Mux}'
set -g status off
set -g status-position bottom
set -g status-style default
set -g status-format[0] '#{?@amx_status_color,#[bg=#{@amx_status_color}#,fg=black],} #{?@amx_status,#{q/h:@amx_status},Agent Mux} '

# A session's environment is exactly the launch environment AgentMux passes
# with -e; a later client never copies its own variables in.
set -g update-environment ''

# Agents outlive every viewer, and an exited agent keeps its pane, exit
# status, and screen until AgentMux closes the session.
set -g destroy-unattached off
set -s exit-unattached off
set -g remain-on-exit on
set -g allow-rename off
set -g automatic-rename off
# The pane title is the agent's to set: Claude Code names its turn there, and
# the daemon reads it with the screen. It names no window and no session.
set -g allow-set-title on

# History is held here, in the server, so it outlives every viewer: lines that
# scrolled off a pane are tmux's (history-limit above), and a full-screen
# program keeps its own transcript in a process this server holds. A viewer
# asks for history with the keys below, which no keyboard produces: the app
# sends them for its menu items, so nobody needs a prefix or a tmux key.
#
# Page up and down go to whichever holds the history: tmux's copy mode, or a
# full-screen program's own Page Up and Page Down. Copy mode entered with -e
# ends by itself at the bottom; Escape, q, and Enter leave it too. The vi key
# table is used because its searches leave the cursor at the start of a match,
# so stepping to the previous match always moves.
set -g mode-keys vi
set -s user-keys[0] "\e[5001~"
set -s user-keys[1] "\e[5002~"
set -s user-keys[2] "\e[5003~"
set -s user-keys[3] "\e[5004~"
set -s user-keys[4] "\e[5005~"
set -s user-keys[5] "\e[5006~"
set -s user-keys[6] "\e[5007~"
set -s user-keys[7] "\e[5008~"
bind-key -n User0 if-shell -F '#{pane_in_mode}' { send-keys -X page-up } { if-shell -F '#{alternate_on}' { send-keys PPage } { copy-mode -eu } }
bind-key -n User1 if-shell -F '#{pane_in_mode}' { send-keys -X page-down } { if-shell -F '#{alternate_on}' { send-keys NPage } }
bind-key -n User2 if-shell -F '#{||:#{pane_in_mode},#{!:#{alternate_on}}}' { copy-mode -e ; send-keys -X history-top }
bind-key -n User3 if-shell -F '#{pane_in_mode}' { send-keys -X cancel }
bind-key -n User4 if-shell -F '#{alternate_on}' { copy-mode -e ; command-prompt -i -T search -p "Find on visible screen:" { send-keys -X search-backward-incremental -- "%%" } } { copy-mode -e ; command-prompt -i -T search -p "Find in terminal history:" { send-keys -X search-backward-incremental -- "%%" } }
bind-key -n User5 if-shell -F '#{pane_in_mode}' { send-keys -X search-again }
bind-key -n User6 if-shell -F '#{pane_in_mode}' { send-keys -X search-reverse }
# Marks what went wrong: every error, failure, warning, and deprecation in the
# history is highlighted, from the last one up, and the same key again goes
# back to the live screen. A pattern with no capital matches any case, and
# the parentheses are what make tmux read it as a regular expression. A
# full-screen program keeps its own transcript, so there the key is handed on
# as the F3 the viewer pressed, which is that program's own search.
bind-key -n User7 if-shell -F '#{pane_in_mode}' { send-keys -X cancel } { if-shell -F '#{alternate_on}' { send-keys F3 } { copy-mode -e ; send-keys -X search-backward -- "(error|failed|warning|deprecated)" } }
# F3 is that same key for a terminal with no menu to send it.
bind-key -n F3 if-shell -F '#{pane_in_mode}' { send-keys -X cancel } { if-shell -F '#{alternate_on}' { send-keys F3 } { copy-mode -e ; send-keys -X search-backward -- "(error|failed|warning|deprecated)" } }
bind-key -T copy-mode-vi Escape send-keys -X cancel

# The AgentMux keys for a plain terminal attached here: the
# dashboard, the overview, the reference, and the pickers open in a popup over
# the terminal that pressed the key, and the rest run amx in the background.
# Each runs in the environment of the session the terminal is on. The desktop
# app's menu takes these keys before they are sent, so there they never
# arrive. The lines are generated from internal/keybindings.Tmux.
#
# A popup's command is run by default-shell, so that is the shell the lines
# are written for; no pane uses it, since every agent is started as an argv.
# AMX_BIN is set by the terminal that attaches (amx attach), because this
# server's PATH is that of whatever started it.
set -g default-shell /bin/sh
`
const configTail = `

# The mouse selects, scrolls, and reaches a program that asked for it. tmux's
# own menus and pane shuffling are removed: a right click must never offer to
# kill, respawn, or split an agent's pane.
bind-key -n MouseDown3Pane if-shell -F -t = '#{||:#{mouse_any_flag},#{pane_in_mode}}' { select-pane -t = ; send-keys -M }
unbind-key -n M-MouseDown3Pane
unbind-key -n MouseDown3Status
unbind-key -n M-MouseDown3Status
unbind-key -n MouseDown3StatusLeft
unbind-key -n M-MouseDown3StatusLeft
# tmux 3.8 adds menus on empty space and Ctrl-drag pane creation. Empty-space
# key names are unknown to older supported runtimes; -q keeps sourcing quiet.
unbind-key -q -n MouseDown3Empty
unbind-key -q -n M-MouseDown3Empty
unbind-key -q -n C-MouseDrag1Empty
unbind-key -n C-MouseDrag1Pane
unbind-key -n M-MouseDrag1Pane
unbind-key -n M-MouseDrag1Border
unbind-key -n C-MouseDown1Pane
unbind-key -n C-MouseDown1Status
unbind-key -n MouseDown1Status
unbind-key -n MouseDown1Control7
unbind-key -n MouseDown1Control8
unbind-key -n MouseDown1Control9
unbind-key -n WheelUpStatus
unbind-key -n WheelDownStatus
`

// DetachKey is the key that detaches an attached terminal from a session.
const DetachKey = "F12"

// ViewerKey is something a viewer asks the server to do with a pane's history.
// Each is one of the configuration's user keys: an escape sequence no keyboard
// produces, which a viewer writes to its tmux client.
type ViewerKey int

// The history requests, in user-key order.
const (
	ViewerPageUp ViewerKey = iota
	ViewerPageDown
	ViewerTop
	ViewerBottom
	ViewerFind
	ViewerFindNext
	ViewerFindPrevious
	ViewerMarkers
	viewerKeyCount
)

// CSI is what follows the CSI introducer (ESC [) in the key's sequence.
func (k ViewerKey) CSI() string { return strconv.Itoa(5001+int(k)) + "~" }

// ViewerKeys lists every history request.
func ViewerKeys() []ViewerKey {
	keys := make([]ViewerKey, viewerKeyCount)
	for i := range keys {
		keys[i] = ViewerKey(i)
	}
	return keys
}
