package email

import (
	"bytes"
	"fmt"
	htmltemplate "html/template"
	texttemplate "text/template"
)

var (
	noticeHTML = htmltemplate.Must(htmltemplate.ParseFS(files, "templates/notice.html"))
	noticeText = texttemplate.Must(texttemplate.ParseFS(files, "templates/notice.txt"))
)

type WebhookTurnedOff struct {
	AccountName string
	Live        bool
	URL         string
	Link        string
}

type noticeSection struct {
	Lang       string
	Dir        string
	Align      string
	Heading    string
	Paragraphs []string
	Detail     string
	Action     string
	Link       string
	SignOff    string
}

type noticePage struct {
	Subject  string
	Sections []noticeSection
}

func (templates) WebhookTurnedOff(n WebhookTurnedOff) (*Template, error) {
	modeAr, modeEn := "وضع الاختبار", "test mode"
	if n.Live {
		modeAr, modeEn = "الوضع الحي", "live mode"
	}
	page := noticePage{
		Subject: "تم إيقاف نقطة استقبال webhook / A webhook endpoint was turned off",
		Sections: []noticeSection{
			{
				Lang: "ar", Dir: "rtl", Align: "right",
				Heading: "تم إيقاف نقطة استقبال webhook",
				Paragraphs: []string{
					fmt.Sprintf("فشل تسليم الأحداث إلى نقطة الاستقبال هذه في حساب «%s» (%s) لمدة ثلاثة أيام متواصلة، فأوقفها فِضْرَق ولن يرسل إليها شيئًا حتى تُشغَّل من جديد.", n.AccountName, modeAr),
					"بعد إصلاح الخادم، يمكن تشغيل نقطة الاستقبال من لوحة التحكم وإعادة إرسال الأحداث الفائتة، أو جلبها من واجهة الأحداث خلال 30 يومًا.",
				},
				Detail: n.URL, Action: "فتح نقطة الاستقبال", Link: n.Link, SignOff: "فريق فِضْرَق",
			},
			{
				Lang: "en", Dir: "ltr", Align: "left",
				Heading: "A webhook endpoint was turned off",
				Paragraphs: []string{
					fmt.Sprintf("Deliveries to this endpoint in %s (%s) failed for three days straight, so Fidraq turned it off. Nothing more is sent to it until it is turned back on.", n.AccountName, modeEn),
					"Once the server is fixed, turn the endpoint on in the dashboard and resend what it missed, or fetch it from the events API within 30 days.",
				},
				Detail: n.URL, Action: "Open the endpoint", Link: n.Link, SignOff: "The Fidraq team",
			},
		},
	}
	var html, text bytes.Buffer
	if err := noticeHTML.Execute(&html, page); err != nil {
		return nil, fmt.Errorf("render the webhook notice: %w", err)
	}
	if err := noticeText.Execute(&text, page); err != nil {
		return nil, fmt.Errorf("render the webhook notice text: %w", err)
	}
	return &Template{Subject: page.Subject, HTML: html.String(), Text: text.String()}, nil
}
