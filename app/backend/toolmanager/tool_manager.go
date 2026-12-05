package toolmanager

import (
	"github.com/gofiber/fiber/v2/log"
	"gopkg.in/yaml.v3"
	"nexussds.com/jobrunr/app/persistence"
	"os"
	"path/filepath"
	"strings"
)

func GetTools() map[string]Tool {
	toolsFolder, _ := filepath.Abs(persistence.SpecialFolders["tools"])
	tools := make(map[string]Tool)
	log.Infof("Reading tools from folder: %s", toolsFolder)
	files, err := os.ReadDir(toolsFolder)
	if err != nil {
		log.Errorf("Error reading tools folder: %s", err)
		return tools
	}

	for _, file := range files {
		log.Infof("Found file: %s", file.Name())
		if strings.HasSuffix(file.Name(), ".tool.yaml") {
			toolName := strings.ToUpper(strings.TrimSuffix(file.Name(), ".tool.yaml"))

			yamlFile, err := os.ReadFile(filepath.Join(toolsFolder, file.Name()))
			if err != nil {
				continue
			}

			var tool Tool
			err = yaml.Unmarshal(yamlFile, &tool)
			if err != nil {
				continue
			}

			tool.resolveExternal()
			tools[toolName] = tool
		}
	}

	return tools
}

func GetTool(toolName string) *Tool {
	tools := GetTools()
	if tool, exists := tools[strings.ToUpper(toolName)]; exists {
		return &tool
	} else {
		return nil
	}
}

func GetToolDecodes() map[string]string {
	tools := GetTools()
	decodes := make(map[string]string)
	for key, tool := range tools {
		decodes[key] = tool.Title
	}
	return decodes
}
