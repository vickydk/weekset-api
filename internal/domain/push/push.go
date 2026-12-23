// Package push is which schedule change alerts a phone, and in which words.
package push

import "errors"

// ErrBadSettings is a phone this API cannot send to.
var ErrBadSettings = errors.New("check the device details")

// Settings is what one person wants to hear about. Reminders are planned on the
// phone, and only the choice is stored here.
type Settings struct {
	Requests  bool
	Changes   bool
	Reminders bool
}

// DefaultSettings holds until the person chooses.
var DefaultSettings = Settings{Requests: true, Changes: true, Reminders: true}

// ValidLanguage reports whether alerts exist in this language.
func ValidLanguage(language string) bool { return language == "en" || language == "id" }

// ValidPlatform reports whether the push service knows this phone.
func ValidPlatform(platform string) bool { return platform == "ios" || platform == "android" }

type words struct {
	request bool
	en, id  string
}

// alerts has no name, workout, limit or balance. A locked phone shows this text
// to anybody. A notice that is not listed stays in the app.
var alerts = map[string]words{
	"requested":        {true, "A client asked for a session.", "Klien meminta sesi."},
	"series_requested": {true, "A client asked for a fixed week.", "Klien meminta jadwal tetap."},
	"moved":            {true, "A client changed the hour of a request.", "Klien mengubah jam permintaan."},
	"move_requested":   {true, "A client asked to move a session.", "Klien meminta sesi dipindah."},
	"move_dropped":     {true, "A client took back a move request.", "Klien membatalkan permintaan pindah."},

	"confirmed":        {false, "Your session is confirmed.", "Sesi dikonfirmasi."},
	"declined":         {false, "Your session request was declined.", "Permintaan sesi ditolak."},
	"series_confirmed": {false, "Your fixed week is confirmed.", "Jadwal tetap dikonfirmasi."},
	"series_declined":  {false, "Your fixed week was declined.", "Jadwal tetap ditolak."},
	"cancelled":        {false, "A session was cancelled.", "Sesi dibatalkan."},
	"late_cancelled":   {false, "A session was cancelled late.", "Sesi dibatalkan terlambat."},
	"series_cancelled": {false, "Your fixed week was cancelled.", "Jadwal tetap dibatalkan."},
	"move_confirmed":   {false, "Your session has a new hour.", "Sesi punya jam baru."},
	"move_declined":    {false, "Your session stays at the old hour.", "Sesi tetap di jam lama."},
	"trainer_changed":  {false, "Another trainer will take your session.", "Pelatih lain akan memimpin sesi."},
	"trainer_assigned": {false, "You have a new trainer.", "Ada pelatih baru untuk Anda."},
	"trainer_left":     {false, "Your trainer has left.", "Pelatih Anda sudah tidak di sini."},
	"cover_assigned":   {false, "You have a cover session.", "Ada sesi pengganti untuk Anda."},
	"cover_arranged":   {false, "Another trainer covers one of your sessions.", "Pelatih lain menggantikan satu sesi Anda."},
	"cover_ended":      {false, "You no longer cover a session.", "Sesi pengganti tidak jadi."},
	"cover_returned":   {false, "A session is yours again.", "Satu sesi kembali ke Anda."},
	"client_assigned":  {false, "You have a new client.", "Ada klien baru untuk Anda."},
}

// Text is the alert for a kind of notice. It is empty when this person does not
// get one.
func Text(kind, language string, settings Settings) string {
	found, ok := alerts[kind]
	if !ok || found.request && !settings.Requests || !found.request && !settings.Changes {
		return ""
	}
	if language == "id" {
		return found.id
	}
	return found.en
}
