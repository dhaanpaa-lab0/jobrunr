package utility

import (
	"bufio"
	"encoding/json"
	"github.com/gofiber/fiber/v2/log"
	"github.com/gofiber/websocket/v2"
	"github.com/google/uuid"
	"os/exec"
	"strings"
)

func GenerateID() string {
	id, errNewV7 := uuid.NewV7()
	if errNewV7 != nil {
		return ""
	}
	return strings.Replace(id.String(), "-", "", -1)
}

func AsJson(v interface{}) []byte {
	outputAsJson, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	} else {
		return outputAsJson
	}

}

func AsJsonString(v interface{}) string {
	return string(AsJson(v))
}

func AsJsonPretty(v interface{}) []byte {
	outputAsJson, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return []byte("{}")
	} else {
		return outputAsJson
	}
}

func AsJsonPrettyString(v interface{}) string {
	return string(AsJsonPretty(v))
}

func ExecCommandLineByLine(name string, conn *websocket.Conn, onEmitLine func(s string, conn *websocket.Conn), args ...string) {
	cmdLineByLine := exec.Command(name, args...)
	stdoutPipe, errUsingStdoutPipe := cmdLineByLine.StdoutPipe()
	stderrPipe, errUsingStderrPipe := cmdLineByLine.StderrPipe()
	if errUsingStdoutPipe != nil {
		onEmitLine(errUsingStdoutPipe.Error(), conn)
	}
	if errUsingStderrPipe != nil {
		onEmitLine(errUsingStderrPipe.Error(), conn)
	}
	if errStartingCmd := cmdLineByLine.Start(); errStartingCmd != nil {
		onEmitLine(errStartingCmd.Error(), conn)
	}

	stderrScanner := bufio.NewScanner(stderrPipe)
	for stderrScanner.Scan() {
		onEmitLine(stderrScanner.Text(), conn)
	}
	if err := stderrScanner.Err(); err != nil {
		onEmitLine(err.Error(), conn)
	}
	stdoutScanner := bufio.NewScanner(stdoutPipe)
	for stdoutScanner.Scan() {
		onEmitLine(stdoutScanner.Text(), conn)
	}
	if err := stdoutScanner.Err(); err != nil {
		onEmitLine(err.Error(), conn)
	}
	if err := cmdLineByLine.Wait(); err != nil {
		onEmitLine(err.Error(), conn)
	}

}

func ExecCommand(name string, args ...string) []string {
	cmd := exec.Command(name, args...)
	stdout, errGettingOutput := cmd.Output()
	if errGettingOutput != nil {
		log.Errorf("Error running command: %s %s", name, strings.Join(args, " "))
		log.Error(errGettingOutput.Error())
		return []string{
			"Error running command: " + name + " " + strings.Join(args, " "),
			errGettingOutput.Error(),
		}
	} else {
		return strings.Split(string(stdout), "\n")
	}
}
