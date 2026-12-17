package api

import (
	"net/http"
	"strings"
)

// iosApp — so'rov App Store'dagi Safar ilovasidanmi. Ilovaning tarmoq so'rovlari "Safar/<build> CFNetwork/... Darwin/..."
// User-Agent bilan keladi (iPhone/iPad Safari'dagi sayt "Mozilla/..." yuboradi, u bunga kirmaydi). Keyingi build'lar
// X-Client-Platform: ios yuborishi mumkin. Apple 2.1(b) / 3.1: iOS ilovasida tashqi sotib olish takliflari ko'rsatilmaydi.
func iosApp(r *http.Request) bool {
	if strings.EqualFold(r.Header.Get("X-Client-Platform"), "ios") {
		return true
	}
	ua := r.UserAgent()
	return strings.HasPrefix(ua, "Safar/") && strings.Contains(ua, "CFNetwork/")
}
