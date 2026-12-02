package api

import (
	"regexp"
	"strings"
	"unicode"

	"yoldosh/internal/store"
)

// OSM dan avtomatik olingan (tekshirilmagan, trust=public) joylar orasida turistga kerak bo'lmagan
// yozuvlar bor: "✈️", "1941-1945", "ГАЗ-24", "Здесь подкармливают нутрий", sport zallar, yopilgan
// klublar, bir joyning bir necha nusxasi. Bu filtr faqat tekshirilmagan yozuvlarga qo'llanadi —
// jamoa yoki tadqiqot tasdiqlagan joylarga tegmaydi.

// Texnika eksponati / model nomi (faqat obidalarda): "ГАЗ-24", "ИЛ-76", "Москвич-407".
var vehicleName = regexp.MustCompile(`^\p{Lu}\p{L}{0,9}-\d{1,4}\p{L}?$`)

// Yopilgan joy.
var closedWords = []string{"бывш", "закрыт", "former ", "closed", "sobiq", "yopilgan"}

// "Ko'ngilochar" emas: sport zal, fitnes, federatsiya, sport maktabi.
var notFunWords = []string{"gym", "fitness", "фитнес", "спортзал", "тренаж", "trenajor", "federat", "федерац",
	"academy", "akademiya", "академ", "тонус", "sport maktab", "спортивн", "boks", "бокс", "crossfit", "кроссфит"}

func letterCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// junkPlace — tekshirilmagan yozuv turistga ko'rsatishga yaroqsizmi.
func junkPlace(p store.Place) bool {
	if p.Trust != "public" {
		return false // jamoa / tadqiqot tasdiqlagan
	}
	name := strings.TrimSpace(p.Name)
	low := strings.ToLower(name)
	switch {
	case letterCount(name) < 4:
		return true
	case p.Category == "monument" && vehicleName.MatchString(name):
		return true
	case containsAny(low, closedWords):
		return true
	case strings.HasPrefix(low, "здесь ") || strings.HasPrefix(low, "here ") || strings.HasPrefix(low, "bu yerda"):
		return true // nom emas, gap: "Здесь подкармливают нутрий"
	case p.Category == "entertainment" && containsAny(low, notFunWords):
		return true
	}
	return false
}

// cleanPlaces — yaroqsizlarni va bir joyning takroriy nusxalarini olib tashlaydi (tartib saqlanadi).
func cleanPlaces(list []store.Place) []store.Place {
	out := list[:0:0]
	var dd dedup
	for _, p := range list {
		if junkPlace(p) {
			continue
		}
		// tekshirilgan joy ham ro'yxatga olinadi — uning OSM dagi nusxasi takror sifatida tushib qoladi
		if dup := dd.seen(p.Name, p.Loc); dup && p.Trust == "public" {
			continue
		}
		out = append(out, p)
	}
	return out
}
