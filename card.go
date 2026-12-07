package main

import (
	"strings"

	"rsc.io/qr"
)

// ── Contact card with QR ──────────────────────────────────────────────────────
// `ssh host card` (and /card in the console) prints a business card with a QR
// code. The QR holds a MECARD, so pointing a phone camera at the terminal
// offers to save Chris as a contact — no typing.

// mecard is the QR payload: a compact contact format phone cameras recognise.
func mecard() string {
	return "MECARD:N:Dcosta,Chris;EMAIL:" + email + ";URL:https://chrisdco.vercel.app;;"
}

// qrBlock renders data as a QR code using half blocks, two modules per text
// row. "Light" modules (and the quiet zone) are drawn filled, so on the usual
// dark terminal background it reads as dark-on-light, which is what scanners
// expect. It needs no color, so it survives pipes and plain-text files.
func qrBlock(data string) string {
	code, err := qr.Encode(data, qr.M)
	if err != nil {
		return ""
	}
	const quiet = 2
	n := code.Size
	light := func(x, y int) bool {
		if x < 0 || y < 0 || x >= n || y >= n {
			return true // quiet zone
		}
		return !code.Black(x, y)
	}
	var b strings.Builder
	for y := -quiet; y < n+quiet; y += 2 {
		for x := -quiet; x < n+quiet; x++ {
			top, bottom := light(x, y), light(x, y+1)
			switch {
			case top && bottom:
				b.WriteRune('█')
			case top:
				b.WriteRune('▀')
			case bottom:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// cardWithQR is the boxed card followed by its QR code.
func cardWithQR() string {
	return cardText() + "\n" + qrBlock(mecard()) + "\nScan to save the contact.\n"
}
