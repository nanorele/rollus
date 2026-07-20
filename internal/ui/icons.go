package ui

import (
	"github.com/nanorele/gio/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

var (
	iconSettings   = mustIcon(icons.ActionSettings)
	iconTable      = mustIcon(icons.ActionViewList)
	iconGallery    = mustIcon(icons.ImageCollections)
	iconDuplicates = mustIcon(icons.ContentContentCopy)
	iconCheck      = mustIcon(icons.ActionDone)
)

func mustIcon(data []byte) *widget.Icon {
	ic, err := widget.NewIcon(data)
	if err != nil {
		panic("ui: failed to load icon: " + err.Error())
	}
	return ic
}
