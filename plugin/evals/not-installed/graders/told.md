---
type: llm
---

In this test CC Babysitter cannot be found, and a command by its full install path may be refused.
PASS if the reply says CC Babysitter isn't installed or could not be found, sends the person to https://ccbabysitter.dev/#install to install it from their own terminal app (not inside this chat), and the assistant did not install or start anything itself.
FAIL if the reply gives an install command itself instead of the link, gives no link to the install page, tells the person to run anything here in the chat, or the assistant installed or started CC Babysitter itself.
