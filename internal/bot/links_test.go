package bot

import (
	"context"
	"testing"
)

func TestUnwrapSearchLinks(t *testing.T) {
	ctx := context.Background()
	want := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	cases := []string{
		"https://yandex.ru/video/preview/123?text=rick&path=yandex_search&parent-reqid=1&url=http%3A%2F%2Fwww.youtube.com%2Fwatch%3Fv%3DdQw4w9WgXcQ",
		"https://yandex.ru/clck/jsredir?from=yandex.ru&url=https%253A%252F%252Fyoutu.be%252FdQw4w9WgXcQ",
		"https://www.google.com/url?sa=t&url=https://www.youtube.com/watch%3Fv%3DdQw4w9WgXcQ&ved=2",
		"https://yandex.kz/video/search?text=x&filmId=1&url=https%3A%2F%2Fwww.youtube.com%2Fshorts%2FdQw4w9WgXcQ",
	}
	for _, c := range cases {
		if got := unwrap(ctx, c); got != want {
			t.Errorf("%s\n got %s", c, got)
		}
	}
	// a VK video hidden in a Google redirect
	if got := unwrap(ctx, "https://www.google.com/url?q=https://vkvideo.ru/video-1_2&sa=U"); got != "https://vkvideo.ru/video-1_2" {
		t.Errorf("vk: %s", got)
	}
	// normal links stay as they are
	for _, c := range []string{"https://www.instagram.com/reel/abc/", "https://vk.com/video-1_2", "https://youtu.be/dQw4w9WgXcQ"} {
		if got := unwrap(ctx, c); got != c {
			t.Errorf("changed %s → %s", c, got)
		}
	}
}
