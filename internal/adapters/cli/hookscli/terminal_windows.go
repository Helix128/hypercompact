package hookscli

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

func enableInstallTerminal(out io.Writer) (func(), error) {
	output, ok := out.(*os.File)
	if !ok {
		return nil, errors.New("output must be a console")
	}
	inputHandle := windows.Handle(os.Stdin.Fd())
	outputHandle := windows.Handle(output.Fd())
	var inputMode, outputMode uint32
	if err := windows.GetConsoleMode(inputHandle, &inputMode); err != nil {
		return nil, err
	}
	if err := windows.GetConsoleMode(outputHandle, &outputMode); err != nil {
		return nil, err
	}
	rawInput := (inputMode &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT)) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	if err := windows.SetConsoleMode(inputHandle, rawInput); err != nil {
		return nil, err
	}
	restore := func() {
		_ = windows.SetConsoleMode(inputHandle, inputMode)
		_ = windows.SetConsoleMode(outputHandle, outputMode)
	}
	if err := windows.SetConsoleMode(outputHandle, outputMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		restore()
		return nil, err
	}
	return restore, nil
}
