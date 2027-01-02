package email

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var imageSrc = regexp.MustCompile(`<img src="([^"]+)"`)

func TestSignupCodeEmailIsCompleteAndItsImagesExist(t *testing.T) {
	const base = "https://club.example"
	msg := SignupCode("a@example.com", "042917", base+"/")

	if !strings.Contains(msg.Subject, "042917") || !strings.Contains(msg.Text, "042917") || !strings.Contains(msg.HTML, ">042917<") {
		t.Fatal("the code must be in the subject, the text and the HTML as one unbroken piece of text")
	}
	if strings.Contains(msg.HTML, "{{") {
		t.Fatal("the HTML has an unfilled placeholder")
	}
	images := imageSrc.FindAllStringSubmatch(msg.HTML, -1)
	if len(images) == 0 {
		t.Fatal("found no images to check")
	}
	for _, m := range images {
		path, ok := strings.CutPrefix(m[1], base+"/")
		if !ok {
			t.Fatalf("image %q must be an absolute URL on the app's own address", m[1])
		}
		if _, err := os.Stat(filepath.Join("..", "..", "web", "public", filepath.FromSlash(path))); err != nil {
			t.Errorf("email image is not served by the web app: %v", err)
		}
	}
}
