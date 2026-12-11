package app

import "testing"

func TestClassifyUserIntentRoutesImageCodeProofreadAndChat(t *testing.T) {
	cases := []struct {
		prompt string
		want   string
	}{
		{"Generate an image of a misty pine forest at dawn", "media.image.generate"},
		{"Draw me a cyberpunk cat wearing goggles", "media.image.generate"},
		{"Create a photo-realistic portrait of a lighthouse keeper", "media.image.generate"},
		{"How does image generation work in diffusion models?", "chat.general"},
		{"Write a Python script to resize an image folder", "code.assist"},
		{"Debug this Go compile error in my HTTP handler", "code.assist"},
		{"Please proofread this email for grammar and clarity", "text.proofread"},
		{"What are three good weekend hikes near Asheville?", "chat.general"},
	}
	for _, tc := range cases {
		got, _ := classifyUserIntent(tc.prompt)
		if got != tc.want {
			t.Errorf("classifyUserIntent(%q) = %q, want %q", tc.prompt, got, tc.want)
		}
	}
}
