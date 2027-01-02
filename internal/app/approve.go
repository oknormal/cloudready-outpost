package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// ---- approve

func (a App) approve(ctx context.Context, arguments []string) error {
	if _, err := a.flags("approve", arguments, nil); err != nil {
		return err
	}
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err != nil {
		return err
	}
	waiting := 0
	for _, one := range said.State.Agents {
		for _, y := range one.Yours {
			waiting++
			question, whole := y.Question()
			if !whole { // a terminal shows all of it, however long
				question.Text += "\n" + ask.Visible(y.Exact)
			}
			if err := a.answer(ctx, question, local.Answer, y.Request); err != nil {
				return err
			}
		}
		if one.State != protocol.Waiting {
			continue
		}
		waiting++
		question := one.Question()
		if one.Name != "" {
			question.Text += fmt.Sprintf("\nThe chat is called %q.", one.Name)
		}
		if err := a.answer(ctx, question, local.Decide, one.Start); err != nil {
			return err
		}
	}
	for _, one := range view.Of(said.State).Needs {
		if !one.Lost {
			continue
		}
		waiting++
		answer, err := a.Terminal.Ask(ctx, ask.Question{Title: fmt.Sprintf("%s, %s: take it off the list?", one.Name, one.Product), Text: one.Doing.Text + ".", Yes: "Take off", No: "Leave it"})
		if errors.Is(err, ask.ErrNobody) {
			return errors.New("only a person can answer this. Run it yourself in a terminal")
		}
		if err != nil {
			return err
		}
		if answer == ask.None {
			return errors.New("not answered. It stays on the list")
		}
		if answer != ask.Yes {
			continue
		}
		done, err := local.Ask(a.Store.Socket(), local.Seen, one.ID, true)
		if err != nil {
			return err
		}
		if !done.Done {
			fmt.Fprintln(a.Out, "That isn't on the list any more.")
		}
	}
	for _, one := range said.State.Agents { // last, so that an answer for something else never comes to one
		if one.Proposes == nil {
			continue
		}
		waiting++
		chat := "a chat without a name"
		if one.Name != "" {
			chat = "“" + protocol.OneLine(one.Name, 60) + "”"
		}
		question := one.Proposes.Question(chat + " (" + one.Product + ")")
		question.Text = strings.Replace(question.Text, "Press Change", "Say Change", 1) // nothing can be pressed here
		if err := a.answer(ctx, question, local.AnswerProposal, one.Proposes.ID); err != nil {
			return err
		}
	}
	if waiting == 0 {
		fmt.Fprintln(a.Out, "Nothing waits for you.")
	}
	return nil
}

// answer puts one question in the terminal, and tells Outpost what was said.
func (a App) answer(ctx context.Context, question ask.Question, do, about string) error {
	answer, err := a.Terminal.Ask(ctx, question)
	if errors.Is(err, ask.ErrNobody) {
		return errors.New("only a person can answer this. Run it yourself in a terminal")
	}
	if err != nil {
		return err
	}
	if answer == ask.None {
		return errors.New("not answered. The agent still waits")
	}
	done, err := local.Ask(a.Store.Socket(), do, about, answer == ask.Yes)
	if err != nil {
		return err
	}
	switch {
	case !done.Done:
		fmt.Fprintln(a.Out, "That doesn't wait any more.")
	case do == local.AnswerProposal && done.Failed != "":
		return errors.New(done.Failed)
	case do == local.AnswerProposal && answer == ask.Yes:
		fmt.Fprintln(a.Out, "Changed.")
		a.sayEarlier(done.State)
	case do == local.AnswerProposal:
		fmt.Fprintln(a.Out, "Nothing was changed.")
	}
	return nil
}
