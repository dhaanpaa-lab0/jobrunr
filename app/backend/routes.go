package backend

import (
	"bufio"
	"encoding/json"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"github.com/gofiber/websocket/v2"
	"nexussds.com/jobrunr/app/backend/toolmanager"
	"os/exec"
	"strings"
)

// SetupRoutes configures all API routes for the application
func SetupRoutes(app *fiber.App) {
	api := app.Group("/api")
	api.Get("/available_tools", availableToolsHandler)
	api.Get("/selected_tool/:tool", selectedToolHandler)
	api.Get("/ws", websocket.New(handleSocketCall))
	api.Get("/ws_text", websocket.New(handleLineModeSocket))
}

func selectedToolHandler(ctx *fiber.Ctx) error {
	tool := ctx.Params("tool")
	tool = strings.ToUpper(tool)
	tool = strings.TrimSpace(tool)
	tools := toolmanager.GetTools()
	if _, exists := tools[tool]; exists {
		return ctx.JSON(tools[tool])
	} else {
		return ctx.JSON(fiber.Map{
			"msg": "Tool not found",
		})
	}
}

func availableToolsHandler(ctx *fiber.Ctx) error {
	return ctx.JSON(toolmanager.GetToolDecodes())
}

func handleLineModeSocket(conn *websocket.Conn) {
	log.Info("New Line Mode Client Connected")
	defer log.Info("Client disconnected")
	for {
		messageType, message, err := conn.ReadMessage()
		if err != nil {
			log.Errorf("read error: %s", err)
			break
		}
		log.Infof("messageType: %d", messageType)
		log.Infof("message: %s", message)
		messageParsed := strings.Split(string(message), "|")
		if len(messageParsed) < 2 {
			log.Errorf("Malformed message: %s", message)
			continue
		}
		messageExecCommand := messageParsed[0]
		log.Infof("messageExecCommand: %s", messageExecCommand)
		messageExecArgs := strings.TrimSpace(strings.Join(messageParsed[1:], " "))
		log.Infof("messageExecArgs: %s", messageExecArgs)
		tool := toolmanager.GetTool(messageExecCommand)
		if tool != nil {
			var args map[string]interface{}
			if err := json.Unmarshal([]byte(messageExecArgs), &args); err != nil {
				log.Errorf("Failed to unmarshal args: %v", err)
				continue
			}

			parsedCmd := tool.GetParsedCommand(args)
			cmdParts := strings.Fields(parsedCmd)
			if len(cmdParts) < 1 {
				log.Error("Empty command")
				continue
			}
			cmd := exec.Command(cmdParts[0], cmdParts[1:]...)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				log.Errorf("Failed to create stdout pipe: %v", err)
				conn.WriteMessage(websocket.TextMessage, []byte(messageExecCommand+"|Error: "+err.Error()+"\n"))
				continue
			}
			stderr, err := cmd.StderrPipe()
			if err != nil {
				log.Errorf("Failed to create stderr pipe: %v", err)
				conn.WriteMessage(websocket.TextMessage, []byte(messageExecCommand+"|Error: "+err.Error()+"\n"))
				continue
			}
			if err := cmd.Start(); err != nil {
				log.Errorf("Failed to start command: %v", err)
				conn.WriteMessage(websocket.TextMessage, []byte(messageExecCommand+"|Error: "+err.Error()+"\n"))
				continue
			}
			go func() {
				scanner := bufio.NewScanner(stdout)
				for scanner.Scan() {
					conn.WriteMessage(websocket.TextMessage, []byte(messageExecCommand+"|"+scanner.Text()+"\n"))
				}
			}()
			go func() {
				scanner := bufio.NewScanner(stderr)
				for scanner.Scan() {
					conn.WriteMessage(websocket.TextMessage, []byte(messageExecCommand+"|"+scanner.Text()+"\n"))
				}
			}()
			if err := cmd.Wait(); err != nil {
				log.Errorf("Command finished with error: %v", err)
				conn.WriteMessage(websocket.TextMessage, []byte(messageExecCommand+"|Error: "+err.Error()+"\n"))
				continue
			}
		}
		//messageExecHandler := realtime.HandlerRegistry[messageExecCommand]
		//if messageExecHandler != nil {
		//	messageExecHandler.Handle(conn, messageExecArgs...)
		//}
		finalOutput := messageExecCommand + "|Command Execute Complete\n"
		conn.WriteMessage(websocket.TextMessage, []byte(finalOutput))
	}
}

func handleSocketCall(conn *websocket.Conn) {

}

func testRouteHandler(ctx *fiber.Ctx) error {
	return ctx.JSON(fiber.Map{
		"msg": "Hello World!",
	})
}
