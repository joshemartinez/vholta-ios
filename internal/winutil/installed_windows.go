package winutil

import "golang.org/x/sys/windows/registry"

// NoteInstalled keeps the version that Windows shows in its list of apps up to date, because Vholta can bring
// itself up to date without the installer. id is the one of installer/vholta.iss.
func NoteInstalled(id, version string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\`+id+`_is1`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if have, _, err := k.GetStringValue("DisplayVersion"); err == nil && have != version {
		_ = k.SetStringValue("DisplayVersion", version)
	}
}
