package ui

// Branded confirmation dialogs, shown in the window like the rest of
// Keyline's UI so they carry the key mark in dev and packaged builds
// alike. They keep the modal, keyboard and destructive-action behavior
// of the native dialogs they replace.

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// confirmRequest is what a confirmation says.
type confirmRequest struct {
	Title       string
	Message     string
	Detail      string
	Action      string
	Destructive bool
}

// AskConfirm opens the branded confirmation. onConfirm runs if the action
// is chosen, onCancel if the dialog is dismissed, Enter is not bound to
// the destructive action.
func (s *State) AskConfirm(req confirmRequest, onConfirm, onCancel func()) {
	s.confirmReq.Set(req)
	s.confirmAction = onConfirm
	s.confirmCancel = onCancel
	s.confirmOpen.Set(true)
}

// ConfirmChosen closes the confirmation and runs its action.
func (s *State) ConfirmChosen() {
	action := s.confirmAction
	s.confirmAction, s.confirmCancel = nil, nil
	s.confirmOpen.Set(false)
	if action != nil {
		action()
	}
}

// ConfirmCancelled closes the confirmation without running its action.
func (s *State) ConfirmCancelled() {
	cancel := s.confirmCancel
	s.confirmAction, s.confirmCancel = nil, nil
	s.confirmOpen.Set(false)
	if cancel != nil {
		cancel()
	}
}

// confirmDismissed handles Escape and a press outside the dialog, which
// close it without choosing.
func (s *State) confirmDismissed() {
	if s.confirmAction == nil && s.confirmCancel == nil {
		return
	}
	cancel := s.confirmCancel
	s.confirmAction, s.confirmCancel = nil, nil
	if cancel != nil {
		cancel()
	}
}

// confirmDialog renders the branded modal over the window.
func confirmDialog(st *State) {
	ui.Watch(st.confirmOpen.Get, func(open, _ bool) {
		if !open {
			st.confirmDismissed()
		}
	})
	ui.Dialog(st.confirmOpen, func(panel ui.Element) {
		req := st.confirmReq.Get()
		panel.Label(req.Title).Style(s.Of(
			s.MaxWidth(460), s.MinWidth(300),
			s.Background(appPalette.bg), s.BorderColor(appPalette.hairline),
		))
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Start), s.Gap(14))).Children(func() {
			brandMark(34)
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(5))).Children(func() {
				ui.Text(req.Title).Style(s.Of(
					s.FontSize(16), s.FontWeight(s.Semibold),
				))
				ui.Text(req.Message).Style(s.Of(
					s.FontSize(fontUI), s.TextColor(appPalette.text),
				))
				if req.Detail != "" {
					ui.Text(req.Detail).Style(s.Of(
						s.FontSize(fontSmall), s.TextColor(appPalette.muted),
					))
				}
			})
		})
		hairline(false)
		ui.Row().Style(s.Of(
			s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0),
		)).Children(func() {
			quietButton("Cancel", st.ConfirmCancelled)
			if req.Destructive {
				dangerButton(req.Action, st.ConfirmChosen)
			} else {
				primaryButton(req.Action, st.ConfirmChosen)
			}
		})
	})
}

// dangerButton is the filled destructive action in a confirmation.
func dangerButton(label string, onClick func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Height(30), s.Padding(0, 14, 0, 14), s.Gap(6),
		s.Radius(radiusCtl), s.Align(s.Center), s.Justify(s.Center),
		s.FontSize(fontUI), s.FontWeight(s.Semibold),
		s.TextColor(s.Hex("#ffffff")), s.Background(dangerFill),
		s.Hover(s.Background(dangerFill.MixOklab(s.Hex("#000000"), 0.12))),
		s.Pressed(s.Scale(0.97)),
		snapPose,
	).Label(label)
	b.Children(func() {
		ui.Text(label).Style(s.Of(
			s.FontSize(fontUI), s.FontWeight(s.Semibold), s.NoWrap(true),
		))
	})
	b.OnClick(onClick)
	return b
}

var dangerFill = s.LightDark(s.Hex("#c92a2a"), s.Hex("#a61e1e"))
