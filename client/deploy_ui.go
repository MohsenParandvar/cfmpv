package main

import (
	"context"
	"errors"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// showDeploy signs in to Cloudflare, deploys the Worker and passes its address
// to done. The login token is only kept in memory.
func showDeploy(a fyne.App, w fyne.Window, done func(workerURL string)) {
	if oauthClientID != "" {
		runDeploy(a, w, func(ctx context.Context) (string, error) {
			return oauthLogin(ctx, oauthClientID, a.OpenURL)
		}, done)
		return
	}

	token := widget.NewPasswordEntry()
	token.SetPlaceHolder("Paste the token here")
	open := widget.NewButton("1. Open Cloudflare in the browser", func() {
		if err := a.OpenURL(tokenPageURL()); err != nil {
			dialog.ShowError(err, w)
		}
	})
	help := widget.NewLabel("2. Sign in, then press Continue to summary and Create Token.\n3. Copy the token and paste it below.")
	d := dialog.NewCustomConfirm("Deploy your own server", "Deploy", "Cancel",
		container.NewVBox(open, help, token), func(ok bool) {
			value := strings.TrimSpace(token.Text)
			if !ok || value == "" {
				return
			}
			runDeploy(a, w, func(context.Context) (string, error) { return value, nil }, done)
		}, w)
	d.Resize(fyne.NewSize(520, 260))
	d.Show()
}

func runDeploy(a fyne.App, w fyne.Window, login func(context.Context) (string, error), done func(string)) {
	ctx, cancel := context.WithCancel(context.Background())
	step := widget.NewLabel("Waiting for Cloudflare sign-in...")
	progress := dialog.NewCustom("Deploying", "Cancel",
		container.NewVBox(step, widget.NewProgressBarInfinite()), w)
	finished := false
	progress.SetOnClosed(func() {
		if !finished {
			cancel()
		}
	})
	progress.Show()

	say := func(s string) { fyne.Do(func() { step.SetText(s) }) }
	go func() {
		defer cancel()
		url, online, err := deployWorker(ctx, a, w, login, say)
		fyne.Do(func() {
			finished = true
			progress.Hide()
			switch {
			case errors.Is(err, context.Canceled):
			case err != nil:
				dialog.ShowError(err, w)
			default:
				done(url)
				msg := "Your server is ready:\n" + url
				if !online {
					msg += "\n\nIt may take a few minutes to become reachable."
				}
				dialog.ShowInformation("Deployed", msg, w)
			}
		})
	}()
}

func deployWorker(ctx context.Context, a fyne.App, w fyne.Window,
	login func(context.Context) (string, error), say func(string)) (string, bool, error) {
	token, err := login(ctx)
	if err != nil {
		return "", false, err
	}
	api := newCloudflare(token)
	say("Reading your account...")
	accounts, err := api.accounts(ctx)
	if err != nil {
		return "", false, err
	}
	account, err := chooseAccount(ctx, w, accounts)
	if err != nil {
		return "", false, err
	}
	say("Uploading the Worker...")
	url, err := api.deploy(ctx, account)
	if err != nil {
		return "", false, err
	}
	say("Waiting for the server to come online...")
	return url, waitOnline(ctx, url), nil
}

// chooseAccount asks only when the login can access more than one account.
func chooseAccount(ctx context.Context, w fyne.Window, accounts []cfAccount) (string, error) {
	if len(accounts) == 1 {
		return accounts[0].ID, nil
	}
	picked := make(chan string, 1)
	fyne.Do(func() {
		names := make([]string, len(accounts))
		for i, acc := range accounts {
			names[i] = acc.Name
		}
		list := widget.NewSelect(names, nil)
		list.SetSelectedIndex(0)
		dialog.ShowCustomConfirm("Choose an account", "Deploy", "Cancel", list, func(ok bool) {
			id := ""
			if i := list.SelectedIndex(); ok && i >= 0 {
				id = accounts[i].ID
			}
			picked <- id
		}, w)
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case id := <-picked:
		if id == "" {
			return "", context.Canceled
		}
		return id, nil
	}
}
