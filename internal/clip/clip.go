// Package clip gets an image off the clipboard.
package clip

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

var ErrNoImage = errors.New("There's no image on the clipboard. Copy a screenshot first.")

// SaveImage writes the clipboard image to path as a png.
func SaveImage(path string) error {
	var err error
	switch runtime.GOOS {
	case "darwin":
		err = darwin(path)
	case "windows":
		err = windows(path)
	default:
		err = unix(path)
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	if fi, serr := os.Stat(path); serr != nil || fi.Size() == 0 {
		os.Remove(path)
		return ErrNoImage
	}
	return nil
}

func darwin(path string) error {
	script := `try
	set png to (the clipboard as «class PNGf»)
on error
	error number 1
end try
set f to open for access (POSIX file "` + strings.ReplaceAll(path, `"`, `\"`) + `") with write permission
set eof f to 0
write png to f
close access f`
	if err := exec.Command("osascript", "-e", script).Run(); err != nil {
		return ErrNoImage
	}
	return nil
}

func windows(path string) error {
	ps := `Add-Type -AssemblyName System.Windows.Forms, System.Drawing
$img = [System.Windows.Forms.Clipboard]::GetImage()
if ($img -eq $null) { exit 3 }
$img.Save($env:BM_CLIP_PATH, [System.Drawing.Imaging.ImageFormat]::Png)`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", ps)
	cmd.Env = append(os.Environ(), "BM_CLIP_PATH="+path)
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 3 {
			return ErrNoImage
		}
		return errors.New("Couldn't read the clipboard with PowerShell: " + err.Error())
	}
	return nil
}

func unix(path string) error {
	type tool struct {
		bin  string
		args []string
		list []string // command that lists what's on the clipboard
	}
	var tools []tool
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		tools = append(tools, tool{"wl-paste", []string{"--no-newline", "--type", "image/png"}, []string{"wl-paste", "--list-types"}})
	}
	tools = append(tools, tool{"xclip", []string{"-selection", "clipboard", "-t", "image/png", "-o"}, []string{"xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"}})
	for _, t := range tools {
		if _, err := exec.LookPath(t.bin); err != nil {
			continue
		}
		if types, err := exec.Command(t.list[0], t.list[1:]...).Output(); err == nil && !bytes.Contains(types, []byte("image/png")) {
			return ErrNoImage
		}
		out, err := exec.Command(t.bin, t.args...).Output()
		if err != nil || len(out) == 0 {
			return ErrNoImage
		}
		return os.WriteFile(path, out, 0o644)
	}
	return errors.New("To attach from the clipboard, install wl-clipboard (Wayland) or xclip (X11).")
}
