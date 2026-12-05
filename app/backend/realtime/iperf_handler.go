package realtime

import (
	"github.com/gofiber/websocket/v2"
	"nexussds.com/jobrunr/app/utility"
)

type IperfRunHandler struct{}

func (i IperfRunHandler) Handle(conn *websocket.Conn, messageArgs ...string) error {
	if len(messageArgs) < 1 {
		return nil
	}
	serverIp := messageArgs[0]
	utility.ExecCommandLineByLine("iperf3", conn, emitLine, "-c", serverIp)
	return nil

}

func emitLine(s string, conn *websocket.Conn) {
	line := "RUN_IPERF|" + s + "\n"
	conn.WriteMessage(websocket.TextMessage, []byte(line))
}

//func (i IperfRunHandler) Handle(conn *websocket.Conn, msg SocketMessage) error {
//	resp := SocketMessage{Type: "iperf_run", Data: map[string]string{}}
//	serverIp := msg.Data["serverIp"]
//
//	messages := utility.ExecCommand("iperf3", "-c", serverIp)
//	resp.Data["msg"] = strings.Join(messages, "\n")
//	resp.Data["serverIp"] = serverIp
//	return conn.WriteMessage(websocket.TextMessage, utility.AsJson(resp))
//
//}
