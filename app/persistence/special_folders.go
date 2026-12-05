package persistence

import (
	"os"

	"github.com/gofiber/fiber/v2/log"
)

var SpecialFolders = map[string]string{
	"tmp":        "./tmp",
	"log":        "./log",
	"tools":      "./tools",
	"data":       "./data",
	"output":     "./output",     // CSV results of SQL/MongoDB jobs
	"user_exits": "./user_exits", // Code that can be run on certain events happening in the server
	"storage":    "./storage",    // Used for both user exit scripts as well as JS and Lua scripts for file input and output
}

func init() {
	log.Info("Initializing Special Folders")
	for k, v := range SpecialFolders {
		log.Infof("Initializing Special Folder: %s -> %s", k, v)
		if _, err := os.Stat(v); os.IsNotExist(err) {
			err := os.MkdirAll(v, 0755)
			if err != nil {
				log.Errorf("Failed to create folder %s: %v", v, err)
			} else {
				log.Infof("Created folder: %s", v)
			}
		}

	}
}
