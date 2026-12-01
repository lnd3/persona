package tray

import (
	"os"

	"github.com/godbus/dbus/v5"
)

// available checks for a session bus and a StatusNotifier host (KDE,
// GNOME with the AppIndicator extension, most other desktops). Without
// one an icon would be invisible, and fyne's backend can't quit cleanly
// without a bus.
func available() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return false
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	var has bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&has)
	return err == nil && has
}

func alert(string, string) {}

// notify sends a desktop notification over D-Bus
// (org.freedesktop.Notifications), which every Linux desktop answers.
func notify(title, msg string) bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	const critical = byte(2) // stays until dismissed
	call := obj.Call("org.freedesktop.Notifications.Notify", 0, "persona", uint32(0), "",
		title, msg, []string{}, map[string]dbus.Variant{"urgency": dbus.MakeVariant(critical)}, int32(0))
	return call.Err == nil
}
