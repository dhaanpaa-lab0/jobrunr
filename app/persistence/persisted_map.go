package persistence

import (
	"bufio"
	"os"
	"strings"
)

type PersistedMap struct {
	Items          map[string]interface{} `json:"items"`
	ForceUppercase bool
	StorageFile    string ""
}

func NewPersistedMap(forceUppercase bool, storageFile string) *PersistedMap {
	pm := &PersistedMap{
		Items:          make(map[string]interface{}),
		ForceUppercase: forceUppercase,
		StorageFile:    storageFile,
	}

	pm.LoadFromStorage()

	return pm
}

func (pm *PersistedMap) LoadFromStorage() {
	storageFile := pm.StorageFile
	if storageFile == "" {
		return
	}
	if _, err := os.Stat(storageFile); err == nil {
		file, err := os.Open(storageFile)
		if err == nil {
			defer file.Close()
			scanner := bufio.NewScanner(file)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "--") {
					continue
				}

				if strings.Count(line, "|") == 1 {
					parts := strings.Split(line, "|")
					key := strings.TrimSpace(parts[0])
					if pm.ForceUppercase {
						key = strings.ToUpper(key)
					}
					value := strings.TrimSpace(parts[1])
					pm.Items[key] = value
				}
			}
		}
	}
}

func NewPersistedMapUppercase(storageFile string) *PersistedMap {
	return NewPersistedMap(true, storageFile)
}

func (pm *PersistedMap) Set(key string, value interface{}) {
	pm.Items[key] = value
	pm.SaveToStorage()
}

func (pm *PersistedMap) Remove(key string) {
	delete(pm.Items, key)
	pm.SaveToStorage()
}

func (pm *PersistedMap) Get(key string) interface{} {
	return pm.Items[key]
}

func (pm *PersistedMap) SaveToStorage() {
	storageFile := pm.StorageFile
	file, err := os.Create(storageFile)
	if err == nil {
		defer file.Close()
		for key, value := range pm.Items {
			if pm.ForceUppercase {
				key = strings.ToUpper(key)
			} else {
				key = strings.ToLower(key)
			}
			file.WriteString(key + "|" + value.(string) + "\n")
		}
	}

}

func (pm *PersistedMap) Clear() {
	pm.Items = make(map[string]interface{})
	pm.SaveToStorage()
}

func (pm *PersistedMap) Keys() []string {
	keys := make([]string, 0, len(pm.Items))
	for key := range pm.Items {
		keys = append(keys, key)
	}
	return keys
}

func (pm *PersistedMap) Count() int {
	return len(pm.Items)
}

var AvailableTools = NewPersistedMapUppercase("tools.txt")

func init() {
	if AvailableTools.Count() == 0 {
		AvailableTools.Set("iperf", "iPerf 3")
	}
}
