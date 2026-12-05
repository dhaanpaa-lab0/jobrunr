package toolmanager

import (
	"strings"
	"text/template"
)

type Tool struct {
	Title          string          `yaml:"title" json:"title"`
	Command        string          `yaml:"command" json:"command"`
	ToolParameters []ToolParameter `yaml:"tool_parameters" json:"tool_parameters"`
}

type ToolParameter struct {
	ParamName    string            `yaml:"param_name" json:"param_name"`
	ParamLabel   string            `yaml:"param_label" json:"param_label"`
	ParamOptions map[string]string `yaml:"param_options" json:"param_options"`
}

func (t *Tool) GetParsedCommand(args map[string]interface{}) string {
	tmpl, err := template.New("command").Parse(t.Command)
	if err != nil {
		return t.Command
	}

	var buf strings.Builder
	err = tmpl.Execute(&buf, args)
	if err != nil {
		return t.Command
	}

	return buf.String()
}
