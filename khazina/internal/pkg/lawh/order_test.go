package lawh

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func order(t *testing.T, text string, rtl bool) []string {
	t.Helper()
	latin, err := ParseFont(mustRead(t, "plex-sans-latin-500.woff"))
	require.NoError(t, err)
	arabic, err := ParseFont(mustRead(t, "plex-sans-arabic-arabic-500.woff"))
	require.NoError(t, err)
	tx := Text{Family: NewFamily(latin, arabic), RTL: rtl}
	runes := []rune(text)
	var out []string
	for _, p := range tx.itemize(runes) {
		if s := strings.TrimSpace(string(runes[p.start:p.end])); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func TestALatinWordAtTheEndOfAnArabicLineSitsAtItsLeftEnd(t *testing.T) {
	require.Equal(t, []string{"MPGS", "في", "الحي", "الوضع", "إلى", "الانتقال"}, order(t, "الانتقال إلى الوضع الحي في MPGS", true))
}

func TestBracketsAroundALatinWordInArabicStayOnePair(t *testing.T) {
	require.Equal(t, []string{"اليوم", "Fidraq (MPGS)", "عبر"}, order(t, "عبر Fidraq (MPGS) اليوم", true))
}

func TestAnArabicWordInsideEnglishReadsAsOneRunInItsPlace(t *testing.T) {
	require.Equal(t, []string{"Use", "فِضْرَق", "now"}, order(t, "Use فِضْرَق now", false))
}

func TestALatinNameWithASpaceStaysInReadingOrderInsideArabic(t *testing.T) {
	require.Equal(t, []string{"اليوم", "Docker Compose", "باستخدام", "شغّله"}, order(t, "شغّله باستخدام Docker Compose اليوم", true))
}
