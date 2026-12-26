//go:build darwin

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
)

func TestDesktopTray(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-u", "-B", "../../script/verify_tray.py", binary)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err = cmd.Run()
	if failure, ok := err.(*exec.ExitError); ok && failure.ExitCode() == 77 {
		t.Run("Focus", func(t *testing.T) {
			t.Skip("#231 系统提示占用前台，原窗聚焦 Unknown")
		})
		return
	}
	if err != nil {
		t.Fatal(err)
	}
}

// MyGo 的自动化协议只枚举缓存菜单。子进程用 AppKit 点开本进程的状态栏按钮，读回跟踪中的原生菜单。
func TestMain(m *testing.M) {
	if len(os.Args) != 2 || os.Args[1] != "--tray-desktop" {
		os.Exit(m.Run())
	}
	go func() {
		input := bufio.NewScanner(os.Stdin)
		for input.Scan() {
			command := input.Text()
			mygo.App.WhenReady(func() { desktopCommand(command) })
		}
	}()
	main()
}

var sel = objc.RegisterName

func statusButton(view objc.ID) objc.ID {
	if view.Send(sel("isKindOfClass:"), objc.GetClass("NSStatusBarButton")) != 0 {
		return view
	}
	children := view.Send(sel("subviews"))
	for i := objc.ID(0); i < children.Send(sel("count")); i++ {
		if button := statusButton(children.Send(sel("objectAtIndex:"), i)); button != 0 {
			return button
		}
	}
	return 0
}

func desktopCommand(command string) {
	w := mygo.Windows()[0]
	nsApp := objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication"))
	switch command {
	case "close":
		objc.ID(w.NativeHandle()).Send(sel("performClose:"), 0)
	case "minimize":
		objc.ID(w.NativeHandle()).Send(sel("miniaturize:"), 0)
	case "minimized":
		fmt.Println(w.IsMinimized())
	case "systemPrompt":
		workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(sel("sharedWorkspace"))
		front := workspace.Send(sel("frontmostApplication"))
		id := objc.Send[string](front.Send(sel("bundleIdentifier")), sel("UTF8String"))
		fmt.Println(id == "com.apple.UserNotificationCenter")
	case "quit":
		nsApp.Send(sel("terminate:"), 0)
	default:
		windows := nsApp.Send(sel("windows"))
		for i := objc.ID(0); i < windows.Send(sel("count")); i++ {
			win := windows.Send(sel("objectAtIndex:"), i)
			if button := statusButton(win.Send(sel("contentView"))); button != 0 {
				trackMenu(button, command)
				return
			}
		}
		fmt.Println("null")
	}
}

func trackMenu(button objc.ID, command string) {
	center := objc.ID(objc.GetClass("NSNotificationCenter")).Send(sel("defaultCenter"))
	name := objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), "NSMenuDidBeginTrackingNotification")
	var items []any
	var selected, index objc.ID
	block := objc.NewBlock(func(_ objc.Block, note objc.ID) {
		menu := note.Send(sel("object"))
		inspect := objc.NewBlock(func(_ objc.Block) {
			for i := objc.ID(0); i < menu.Send(sel("numberOfItems")); i++ {
				item := menu.Send(sel("itemAtIndex:"), i)
				if item.Send(sel("isSeparatorItem")) == 0 {
					title := objc.Send[string](item.Send(sel("title")), sel("UTF8String"))
					items = append(items, []any{title, item.Send(sel("isEnabled")) != 0})
					if title == command {
						selected, index = menu, i
					}
				}
			}
			menu.Send(sel("cancelTracking"))
		})
		defer inspect.Release()
		tracking := objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), "NSEventTrackingRunLoopMode")
		modes := objc.ID(objc.GetClass("NSArray")).Send(sel("arrayWithObject:"), tracking)
		objc.ID(objc.GetClass("NSRunLoop")).Send(sel("currentRunLoop")).Send(sel("performInModes:block:"), modes, inspect)
	})
	defer block.Release()
	token := center.Send(sel("addObserverForName:object:queue:usingBlock:"), name, 0, 0, block)
	defer center.Send(sel("removeObserver:"), token)
	button.Send(sel("performClick:"), 0)
	if selected != 0 {
		selected.Send(sel("performActionForItemAtIndex:"), index)
	}
	json.NewEncoder(os.Stdout).Encode(items)
}
