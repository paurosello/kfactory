---
title: "Your first blueprint"
weight: 20
---

# Draw your first blueprint

## 1. Say what you want

Open your coding assistant in the repository and ask for a blueprint:

> Use the kfactory blueprint skill: make this button green.

## 2. Answer a few questions

The assistant reads the code first and asks at most four short questions, only about what the code
does not answer:

> The checkout page has two buttons, "Pay now" and "Save for later". Which one? Always green, or
> only once the form is complete? What is it for?

It fills small gaps with a sensible answer and lists each one under "Assumptions". It also decides
whether the idea needs one issue or several and tells you why. If you disagree, say "make it one
issue" or "split this".

## 3. Check the blueprint

The assistant writes the blueprint to a file, has a fresh agent check it against your issue spec, and
opens it in your browser. The page is served on `127.0.0.1` only. It shows every issue, with its exact
text, and the result of the check. HTML that GitHub would hide, such as a comment, is shown as text. If the file changed after the check, it says that it
is not checked.

The check is advice, and you may send anyway. The factory's gate applies the same issue spec to the
issue on GitHub and has the final say.

**Ask for changes** passes your note to the assistant, which edits the file and shows it again.

## 4. Send it

**Send to the factory** creates the issues with your own `gh` login. Nothing reaches GitHub before
that click. The trigger label (`kfactory` by default) goes on last, so the factory never starts on
half a plan. If sending fails part way, send again: the numbers of the issues already created are in
the file, so they are not created twice. If you edited the file in between, sending stops and names what
differs on GitHub, so that the factory never builds another plan than the one you see.

From here on it is an ordinary issue: follow it as in [Your first issue](../../getting-started/first-issue).

## The commands behind it

The assistant runs these for you. They also work by hand on any blueprint file:

```sh
kfactory blueprint open FILE       # show it in the browser
kfactory blueprint show FILE       # print the same content in the terminal
kfactory blueprint send FILE       # create the issues on GitHub
kfactory blueprint checked FILE    # record that the check found nothing
kfactory blueprint checked --finding "TEXT" FILE    # record a problem it found
```

A blueprint is a small YAML file. For one issue:

```yaml
version: 1
repository: example-org/shop
issues:
  - id: pay-button
    title: Show when "Pay now" is ready to use
    body: |
      ## Problem
      On the checkout page, shoppers don't notice when "Pay now" becomes available.

      ## Desired behaviour
      "Pay now" is green whenever it can be used.

      ## Acceptance criteria
      - [ ] With every required field valid, "Pay now" is green.
      - [ ] When a field becomes invalid again, it goes back to its disabled look.
      - [ ] "Save for later" looks as it does today.
```

For something bigger, [plan a feature](../plan-a-feature).
