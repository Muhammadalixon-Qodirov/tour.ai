package api

import "net/http"

// aiAllowed — foydalanuvchi tashqi AI xizmatiga (Groq) yuborishga qarshi emasmi (Apple 5.1.2(i)).
// Ilova har bir AI so'rovida X-AI-Consent yuboradi: "1" — rozi, "0" — rozi emas. "0" bo'lsa so'rov matni, rasm,
// joylashuv va profil serverdan tashqariga chiqmaydi: suhbat bazadan qidiruvga, aqlli yig'ish kalit so'zlarga o'tadi,
// Lens esa 403 qaytaradi. Sarlavha yo'q bo'lsa (sayt va eski ilova versiyalari) — avvalgidek ishlaydi.
func aiAllowed(r *http.Request) bool { return r.Header.Get("X-AI-Consent") != "0" }
