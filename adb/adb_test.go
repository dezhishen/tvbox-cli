package adb

import (
	"context"
	"strings"
	"testing"
)

const sampleUI = `<?xml version="1.0" encoding="UTF-8"?>
<hierarchy rotation="0">
  <node index="0" text="" class="android.widget.FrameLayout" package="com.fongmi.android.tv" clickable="false" bounds="[0,0][1920,1080]">
    <node index="0" text="搜索" class="android.widget.Button" clickable="true" bounds="[0,0][200,80]" />
    <node index="1" text="" class="android.widget.LinearLayout" clickable="true" bounds="[100,200][700,300]">
      <node index="0" text="犬夜叉" class="android.widget.TextView" clickable="false" bounds="[120,210][500,250]" />
      <node index="1" text="小雅" class="android.widget.TextView" clickable="false" bounds="[120,250][500,290]" />
    </node>
    <node index="2" text="" class="android.widget.LinearLayout" clickable="true" bounds="[100,320][700,420]">
      <node index="0" text="犬夜叉" class="android.widget.TextView" clickable="false" bounds="[120,330][500,370]" />
      <node index="1" text="比特" class="android.widget.TextView" clickable="false" bounds="[120,370][500,410]" />
    </node>
  </node>
</hierarchy>`

func TestParseUIAndElements(t *testing.T) {
	ui, err := ParseUI([]byte(sampleUI))
	if err != nil {
		t.Fatal(err)
	}
	if ui.Width != 1920 || ui.Height != 1080 {
		t.Fatalf("screen size = %dx%d", ui.Width, ui.Height)
	}
	elements := ui.Elements()
	if len(elements) != 2 {
		t.Fatalf("elements = %d, want 2: %+v", len(elements), elements)
	}
	if elements[0].Index != 1 || !strings.Contains(elements[0].Text, "犬夜叉") || !strings.Contains(elements[0].Text, "小雅") {
		t.Fatalf("unexpected first element: %+v", elements[0])
	}
	if elements[1].Text != "犬夜叉 / 比特" {
		t.Fatalf("unexpected second element: %+v", elements[1])
	}
	if x, y := elements[0].Bounds.Center(); x != 400 || y != 250 {
		t.Fatalf("center = (%d,%d)", x, y)
	}
}

func TestTextElementsFallback(t *testing.T) {
	ui, err := ParseUI([]byte(`<hierarchy><node text="" clickable="false" bounds="[0,0][1920,1080]">` +
		`<node text="犬夜叉" clickable="false" bounds="[100,200][500,250]" />` +
		`</node></hierarchy>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(ui.Elements()) != 0 {
		t.Fatalf("clickable elements = %+v", ui.Elements())
	}
	texts := ui.TextElements()
	if len(texts) != 1 || texts[0].Text != "犬夜叉" {
		t.Fatalf("text elements = %+v", texts)
	}
}

func TestFindText(t *testing.T) {
	ui, err := ParseUI([]byte(sampleUI))
	if err != nil {
		t.Fatal(err)
	}
	matches := ui.FindText("小雅")
	if len(matches) != 1 || matches[0].Index != 1 {
		t.Fatalf("matches = %+v", matches)
	}
}

func TestParseBareNode(t *testing.T) {
	ui, err := ParseUI([]byte(`<node text="hello" clickable="true" bounds="[0,0][100,100]" />`))
	if err != nil {
		t.Fatal(err)
	}
	if ui.Root == nil || ui.Root.Text != "hello" {
		t.Fatalf("root = %+v", ui.Root)
	}
}

func TestParseBoundsInvalid(t *testing.T) {
	if _, err := ParseBounds("bad"); err == nil {
		t.Fatal("invalid bounds should fail")
	}
}

func TestConfigTarget(t *testing.T) {
	cfg := Config{Host: "192.168.1.10", Port: 5555, Serial: ""}
	if cfg.Target() != "192.168.1.10:5555" {
		t.Fatalf("target = %q", cfg.Target())
	}
	cfg.Serial = "usb-device"
	if cfg.Target() != "usb-device" {
		t.Fatalf("target = %q", cfg.Target())
	}
	cfg.Host = "192.168.1.10:6000"
	if cfg.NetworkTarget() != "192.168.1.10:6000" {
		t.Fatalf("network target = %q", cfg.NetworkTarget())
	}
}

func TestDumpUIWithRunner(t *testing.T) {
	binary := writeFakeADB(t)
	runner := &fakeRunner{outputs: map[string]string{
		"shell uiautomator dump /sdcard/tvctl-window.xml": "UI hierchary dumped to: /sdcard/tvctl-window.xml",
		"exec-out cat /sdcard/tvctl-window.xml":           sampleUI,
	}}
	client := New(Config{Enabled: true, Path: binary, Host: "127.0.0.1", Port: 5555}, runner)
	ui, err := client.DumpUI(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ui.Elements()) != 2 {
		t.Fatalf("elements = %+v", ui.Elements())
	}
}

func TestReadyWithRunner(t *testing.T) {
	binary := writeFakeADB(t)
	runner := &fakeRunner{outputs: map[string]string{
		"version": "Android Debug Bridge version 1.0.41",
		"devices": "List of devices attached\n127.0.0.1:5555\tdevice",
	}}
	client := New(Config{Enabled: true, Path: binary, Host: "127.0.0.1", Port: 5555}, runner)
	status, err := client.Ready(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Connected || status.Target != "127.0.0.1:5555" {
		t.Fatalf("status = %+v", status)
	}
	if status.Version != "Android Debug Bridge version 1.0.41" {
		t.Fatalf("version = %q", status.Version)
	}
}

func TestReadyDisabled(t *testing.T) {
	client := New(Config{Enabled: false, Path: "missing-adb"}, nil)
	status, err := client.Ready(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled || status.Connected {
		t.Fatalf("status = %+v", status)
	}
}
