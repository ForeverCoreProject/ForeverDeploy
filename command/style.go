package command

import "github.com/charmbracelet/lipgloss"

// lipgloss drops the color by itself when the output is not a terminal (a pipe, a file, Forever Control reading it)
// or NO_COLOR is set, so what scripts and the app parse stays plain. Only help is styled: what the commands write is
// read by make, by Forever Control and by Argo CD, and stays byte for byte as it was.
var colAccent = lipgloss.AdaptiveColor{Light: "#5A56E0", Dark: "#7D79F2"}

var styles = struct {
	title, heading lipgloss.Style
}{
	title:   lipgloss.NewStyle().Bold(true).Foreground(colAccent),
	heading: lipgloss.NewStyle().Bold(true),
}
