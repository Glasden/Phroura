package e2e

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"

	"phroura/internal/drive"
)

// The platform file chooser is outside mygo's automation tree. Identify its
// process by the isolated test window's title and use the native dialog's
// filename field and Open button, independently of the desktop language.
const chatAttachmentPicker = `
$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
public static class TestPickerWindows {
    private delegate bool EnumCallback(IntPtr hwnd, IntPtr data);
    [DllImport("user32", CharSet = CharSet.Unicode)]
    public static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string cls, string title);
    [DllImport("user32")]
    public static extern IntPtr GetWindow(IntPtr hwnd, uint command);
    [DllImport("user32")]
    public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out int process);
    [DllImport("user32")]
    private static extern bool EnumChildWindows(IntPtr hwnd, EnumCallback callback, IntPtr data);
    [DllImport("user32")]
    private static extern int GetDlgCtrlID(IntPtr hwnd);
    [DllImport("user32", CharSet = CharSet.Unicode)]
    private static extern int GetClassName(IntPtr hwnd, StringBuilder cls, int size);
    [DllImport("user32", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr SendMessageTimeout(IntPtr hwnd, uint message, IntPtr wParam,
        string text, uint flags, uint timeout, out IntPtr result);
    [DllImport("user32")]
    public static extern bool PostMessage(IntPtr hwnd, uint message, IntPtr wParam, IntPtr lParam);
    [DllImport("user32")]
    public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32")]
    public static extern bool IsWindowEnabled(IntPtr hwnd);
    public static string Class(IntPtr hwnd) {
        var text = new StringBuilder(128);
        GetClassName(hwnd, text, text.Capacity);
        return text.ToString();
    }
    public static IntPtr Child(IntPtr parent, int id, string cls) {
        IntPtr found = IntPtr.Zero;
        EnumChildWindows(parent, (hwnd, data) => {
            if ((id < 0 || GetDlgCtrlID(hwnd) == id) && (cls == null || Class(hwnd) == cls)) {
                found = hwnd;
                return false;
            }
            return true;
        }, IntPtr.Zero);
        return found;
    }
    public static string Controls(IntPtr parent) {
        var controls = new List<string>();
        EnumChildWindows(parent, (hwnd, data) => {
            controls.Add(Class(hwnd) + ":" + GetDlgCtrlID(hwnd));
            return true;
        }, IntPtr.Zero);
        return String.Join(", ", controls.ToArray());
    }
    public static string SetFile(IntPtr edit, string file) {
        IntPtr result;
        IntPtr ok = SendMessageTimeout(edit, 0x000C, IntPtr.Zero, file, 2, 3000, out result); // WM_SETTEXT, SMTO_ABORTIFHUNG
        if (ok == IntPtr.Zero) return "WM_SETTEXT failed with Win32 error " + Marshal.GetLastWin32Error();
        if (result == IntPtr.Zero) return "The filename control rejected WM_SETTEXT";
        return "";
    }
}
'@
$nil = [IntPtr]::Zero
$owner = [TestPickerWindows]::FindWindowEx($nil, $nil, 'MyGoWindow', $env:PHROURA_E2E_PICKER_OWNER)
if ($owner -eq $nil) { throw 'The E2E window was not found' }
$ownerID = 0
[TestPickerWindows]::GetWindowThreadProcessId($owner, [ref]$ownerID) | Out-Null
$ownerProcess = [System.Diagnostics.Process]::GetProcessById($ownerID)
$null = $ownerProcess.Handle
$deadline = [DateTime]::UtcNow.AddSeconds(15)
$issue = 'No file dialog owned by the E2E window'
while ([DateTime]::UtcNow -lt $deadline) {
    $after = $nil
    while ($true) {
        $after = [TestPickerWindows]::FindWindowEx($nil, $after, '#32770', [NullString]::Value)
        if ($after -eq $nil) { break }
        if ([TestPickerWindows]::GetWindow($after, 4) -ne $owner) { continue } # GW_OWNER
        $field = [TestPickerWindows]::Child($after, 1148, [NullString]::Value) # cmb13
        $open = [TestPickerWindows]::Child($after, 1, 'Button') # IDOK
        if ($field -ne $nil -and [TestPickerWindows]::Class($field) -ne 'Edit') {
            $field = [TestPickerWindows]::Child($field, -1, 'Edit')
        }
        if ($field -eq $nil -or $open -eq $nil) {
            $issue = 'Owned dialog has no filename field or Open button: ' + [TestPickerWindows]::Controls($after)
            continue
        }
        if (![TestPickerWindows]::IsWindowVisible($field) -or ![TestPickerWindows]::IsWindowEnabled($field)) {
            $issue = 'Filename field is not ready: ' + [TestPickerWindows]::Controls($after)
            continue
        }
        $setError = [TestPickerWindows]::SetFile($field, $env:PHROURA_E2E_PICKER_FILE)
        if ($setError) { throw $setError }
        if (![TestPickerWindows]::PostMessage($open, 0x00F5, $nil, $nil)) { throw 'Pressing Open failed' } # BM_CLICK
        if ($ownerProcess.WaitForExit(500)) {
            throw ("E2E app exited after opening a file (0x{0:X8})" -f $ownerProcess.ExitCode)
        }
        exit 0
    }
    Start-Sleep -Milliseconds 100
}
throw $issue
`

func pickChatAttachment(t *testing.T, w *terminal, file string) {
	t.Helper()
	x, y, ok := w.One(drive.ByLabel(tx.ChatAttach()).Role("button")).Center()
	if !ok {
		t.Fatal("the attachment button has no bounds")
	}
	pickFileAt(t, w, file, x, y)
	w.Shown("the attachment card", drive.ByLabel(filepath.Base(file)))
}

// pickFileAt clicks (x, y), which opens the system's file chooser, and
// answers the chooser with file.
func pickFileAt(t *testing.T, w *terminal, file string, x, y float64) {
	t.Helper()
	windowsInfo, err := w.C.Windows()
	if err != nil {
		t.Fatal(err)
	}
	if len(windowsInfo) != 1 || !strings.HasSuffix(windowsInfo[0].Title, testBuildName) {
		t.Fatal("cannot identify the test window for the file chooser")
	}
	ctx, cancel := context.WithTimeout(context.Background(), waitLong)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", chatAttachmentPicker)
	cmd.Env = append(os.Environ(),
		"PHROURA_E2E_PICKER_OWNER="+windowsInfo[0].Title,
		"PHROURA_E2E_PICKER_FILE="+file)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	done := make(chan string, 1)
	go func() {
		out, err := cmd.CombinedOutput()
		if err != nil {
			done <- err.Error() + "\n" + string(out)
			return
		}
		done <- ""
	}()
	// The app's main thread is in the native modal loop until the picker
	// closes. Send a click without waiting for the mygo window to settle.
	if err := w.C.Input(drive.Click(x, y)); err != nil {
		t.Fatal(err)
	}
	if failure := <-done; failure != "" {
		t.Fatal(failure)
	}
}

func writeChatTestPNG(t *testing.T, file string, fill color.Color) {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, 12, 8))
	draw.Draw(picture, picture.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, picture)
	closeErr := f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

// TestCodexChatAttachments uses the Windows file picker, the real helper and
// uploads, and a real Codex TUI. The mock acknowledges only requests with the
// expected image blocks or the literal, quoted path of the text attachment.
func TestCodexChatAttachments(t *testing.T) {
	r := newRig(t)
	w, home := r.connectCodexChat("codex-attachment-seed")
	dir := t.TempDir()
	photo := filepath.Join(dir, "shot with spaces.png")
	only := filepath.Join(dir, "other shot.png")
	runID := strings.TrimPrefix(filepath.Base(r.dir), "phroura-e2e-")
	notes := filepath.Join(dir, "notes with spaces "+runID+".txt")
	const content = "Text bytes from the Windows attachment fixture.\n"
	writeChatTestPNG(t, photo, color.NRGBA{R: 200, G: 60, A: 255})
	writeChatTestPNG(t, only, color.NRGBA{G: 80, B: 190, A: 255})
	if err := os.WriteFile(notes, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	box := drive.ByLabel(tx.ChatComposer())
	send := drive.ByLabel(tx.ChatSend()).Role("button")
	cards := drive.ByLabel(tx.ChatAttachments())
	imageCount := drive.ByLabel(tx.ChatUserImage()).Role("button")
	submit := func(marker string) {
		w.WaitFor("attachments uploaded and send enabled", func(tree *drive.Tree) bool {
			nodes := tree.Find(send)
			return len(nodes) == 1 && !nodes[0].Has("disabled")
		})
		w.Click(send)
		w.Gone("the sent attachment cards", cards)
		r.srv.codexReplyWritten(home, marker)
		w.chatShows(codexEchoReply(marker))
	}
	images := func(n int) {
		w.WaitFor("each sent image's tile in Chat", func(tree *drive.Tree) bool {
			return len(tree.Find(imageCount)) == n
		})
	}

	pickChatAttachment(t, w, notes)
	submit("codex-attachment-text-file")
	remote := strings.TrimSuffix(r.srv.must("find \"$HOME/.phroura/uploads\" -type f -name "+shellQuote(filepath.Base(notes))+" -print"), "\n")
	if remote == "" || strings.Contains(remote, "\n") {
		t.Fatalf("expected one uploaded text file, got %q", remote)
	}
	if got := r.srv.must("cat -- " + shellQuote(remote)); got != content {
		t.Fatalf("uploaded text file holds %q, want %q", got, content)
	}

	pickChatAttachment(t, w, photo)
	const marker = "codex-attachment-with-text"
	w.Click(box)
	if err := w.C.Type("S7:image " + marker); err != nil {
		t.Fatal(err)
	}
	if got := w.One(box).Value; got != "S7:image "+marker {
		t.Fatalf("the composer holds %q", got)
	}
	w.snap("codex-attachment-before-send")
	submit(marker)
	w.chatShows("S7:image " + marker)
	images(1)

	pickChatAttachment(t, w, only)
	if got := w.One(box).Value; got != "" {
		t.Fatalf("the composer holds text before image-only send: %q", got)
	}
	submit("codex-attachment-only")
	images(2)

	w.snap("codex-attachments-sent")

	// Codex records the image-only message's picture as a local_image, a path on
	// the server that serve reads. Its tile opens the full-window view, which says
	// the picture's own size only once those bytes have come.
	var last drive.Node
	for _, tile := range w.WaitFor("both sent images' tiles", func(tree *drive.Tree) bool {
		return len(tree.Find(imageCount)) == 2
	}).Find(imageCount) {
		if tile.Bounds != nil && (last.Bounds == nil || tile.Bounds.Y > last.Bounds.Y) {
			last = tile
		}
	}
	x, y, ok := last.Center()
	if !ok {
		t.Fatal("the image-only message's tile has no bounds")
	}
	w.ClickAt(x, y)
	size, _, _ := strings.Cut(tx.ImageCaption(12, 8, "\x00", "", 0), "\x00")
	w.Shown("the sent picture at its own size", drive.ByLabelPrefix(size))
	w.snap("codex-attachment-zoom")
	w.Key("Escape")
	w.Gone("the full-window view", drive.ByLabel(tx.ImageZoomClose()))
}
