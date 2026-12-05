package realtime

import "github.com/gofiber/websocket/v2"

type SocketMessage struct {
	Type string            `json:"type"`
	Data map[string]string `json:"data"`
}
type MessageHandler interface {
	Handle(conn *websocket.Conn, messageArgs ...string) error
}

var HandlerRegistry = map[string]MessageHandler{}

func RegisterHandler(messageType string, handler MessageHandler) {
	HandlerRegistry[messageType] = handler
}
func init() {

	RegisterHandler("RUN_IPERF", &IperfRunHandler{})
	// Add more handlers here, e.g., RegisterHandler("chat", &ChatHandler{})
}
