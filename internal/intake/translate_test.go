package intake

import "testing"

func TestDetectNonEnglishLanguage(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		wantLang string
		wantNon  bool
	}{
		{
			name:     "Chinese datasheet",
			text:     "3.5寸SPI模块使用说明。本模块采用ST7796S驱动芯片，支持电容触摸屏和SD卡接口，供电电压支持3.3V和5V。",
			wantLang: "Chinese",
			wantNon:  true,
		},
		{
			name:     "French article",
			text:     "Bonjour, cette documentation explique comment configurer les paramètres pour les cartes électroniques avec une alimentation stable dans le boîtier. Nous recommandons aussi de vérifier les broches.",
			wantLang: "French",
			wantNon:  true,
		},
		{
			name:     "German manual",
			text:     "Diese Anleitung beschreibt die Installation und die Konfiguration für das Modul mit einer stabilen Spannungsversorgung. Die Anschlüsse sind nicht vertauschbar und werden durch den Controller gesteuert.",
			wantLang: "German",
			wantNon:  true,
		},
		{
			name:     "English manual",
			text:     "This user manual describes how to connect the 3.5-inch SPI display module to your microcontroller with 3.3V or 5V power and check the pinout table before wiring.",
			wantLang: "English",
			wantNon:  false,
		},
	}
	for _, tc := range cases {
		lang, non := DetectNonEnglishLanguage(tc.text)
		if non != tc.wantNon || (tc.wantNon && lang != tc.wantLang) {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", tc.name, lang, non, tc.wantLang, tc.wantNon)
		}
	}
}
