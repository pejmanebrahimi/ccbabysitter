# Changelog

Versions follow MAJOR.MINOR.PATCH, with a pre-release such as 0.5.0-rc.1 published as MAJOR.MINOR.PATCH-<pre> under a heading of the same name. Patch for fixes with no visible change, minor for new or visibly changed behaviour, major when the state file or a flow changes so that old state is no longer valid. Bump when a build is handed out or put into use, not on every edit. Changes merged since the last release are listed under Unreleased until the next one.

## 0.18.0 (2026-12-28)

- Fixed: a babysat session whose folder was deleted, such as a worktree removed after its work was done, was tried three times in 30 seconds before it was shown as stuck, and each Activity line offered a "Run by hand" command that could not work, since it starts by going into that folder. It is now stuck at the first try, and Activity says the folder no longer exists. Put the folder back and press Try again, or stop babysitting it (#162).

## 0.17.0 (2026-12-21)

- Fixed: a babysat terminal session that crashed or was killed could be taken for one quit on purpose, and was not brought back. On Windows any crash could end this way, and on other systems one followed within seconds by another Claude Code session starting. Since 0.16.0, CC Babysitter tells the two apart by a file a crash leaves, which Claude Code can clear away before the check. It now looks as soon as the session is gone, remembers what it saw, and also counts a second file that stays. When another session starts in the same moment, it brings the session back, since nothing then tells a quit (#6).
- Changed: a babysat session that you delete in Claude Desktop, while Desktop still runs it, is no longer brought back in the background, as already with one you archive there. Its babysitting ends and Activity says why. Only on macOS, where the place of Desktop's records is known (part of #122).
- Changed: Back to Desktop and Back to VS Code keep the session babysat. It waits on the Babysat list as handed back, is not brought back and does not keep the computer awake meanwhile, and is babysat as usual once it runs in its app again. Before, handing a session back ended its babysitting. `ccbabysitter back S --yes` does the same from the command line. `ccbabysitter stop` still ends the babysitting too. In `--json`, `state` can be `handedback` (#124).
- Added: Back to Terminal, in the menu of a card in the background whose session came from a terminal, on a computer with a display. It ends the background copy and opens a terminal with the session in its folder, still babysat. End background copy stays, for ending the babysitting as well (#124).
- Added: the troubleshooting page says why a session you look at in Claude Desktop's sidebar can still read Background on the page (#123).
- Added: when `ccbabysitter` starts in a terminal, a small kangaroo from the page stands above what it prints. She shows only where the terminal has the colours and characters for her, never in a pipe or with `NO_COLOR` set (#22).

## 0.16.0 (2026-12-20)

- Changed: the page no longer keeps its key in a cookie. Browsers send a cookie for `127.0.0.1` to every port on it, so on a computer shared with other accounts, another account's local server could receive it. The page now keeps the key in the browser's storage for its own address and port, sends it with each request, and reads live updates with a request that carries it. The first visit after upgrading deletes the cookie an earlier version set. A page opened before the upgrade asks for its key: open the address `ccbabysitter status` prints, and the page keeps working after restarts. A page that `ccbabysitter` opens works until the next restart, as before (#7).
- Changed: the address `ccbabysitter`, `ccbabysitter status` and the start banner print no longer carries the page's key. It carries a token that opens the page once, within 10 minutes, long enough to set up an SSH tunnel first, so an address found later in scrollback or a browser's history is worth nothing. Addresses printed by earlier versions still carry the key; to replace it, run `ccbabysitter quit`, delete the `page-key` file in the state folder, and run `ccbabysitter` again. The page it opens keeps the key and keeps working after restarts. `status --json` gives the same kind of address in `url`. Scripts that need the key read the `page-key` file in the state folder; `--url` takes an address with either the key or a printed token, which works for one command. `--demo` still prints its key, since it opens nothing real (#8).
- Changed: when more than one babysat session goes down in Claude Desktop in the same moment while Desktop keeps running, as it does when it pauses idle sessions to free memory, Activity and the In background card say "Claude Desktop paused several sessions at once, as it does to free memory", and one line names it for all of them, instead of a reason that reads like a crash. One session alone keeps the plain line, and so do sessions first seen gone just after the computer woke (#151).
- Changed: a babysat terminal session that you quit on purpose, with `/exit` or Ctrl+C twice, is no longer started again in the background. Its babysitting ends and Activity says why. CC Babysitter tells a quit from a lost window by what is left: after a quit, Claude Code has removed the session's file and the shell that started `claude` still runs, 10 seconds later, while a closed window or a dropped SSH connection ends that shell, and a crash or `kill -9` leaves the file. A session not started from a shell, and sessions in Claude Desktop and VS Code, are brought back as before (part of #6).

## 0.15.0 (2026-12-20)

- Changed: Activity keeps its newest 500 entries in the state folder, in `activity.jsonl`, so the page and `ccbabysitter activity` show what happened before a restart or an upgrade, with the stop and start lines in between. The first start after upgrading brings the earlier entries in from `log.txt` (#14).
- Added: a card warning (won't come back, Remote Control off, Stuck, not responding) and an Activity line about something CC Babysitter did by itself link to their entry in the docs' troubleshooting page with Why? (#36).
- Changed: on a machine with wget and no curl, `install.sh` now stops, and installs nothing, when the download is redirected to an address that is not https://, as it already did with curl, or when its wget does not show the redirects, as wget2 does with -q (#9).
- Fixed: on a Linux machine whose clock steps by minutes after boot, such as one without a hardware clock, a running CC Babysitter could take its own lock for a stale one: the commands said it was not running, and a second copy could start. Beside the lock it now also records the boot id and the process's start in ticks since boot, which a clock step leaves alone (#155).
- Changed: when a session that had Remote Control comes back in the background without it, CC Babysitter tries once more: after 5 minutes it restarts the background copy with `claude respawn`, which keeps the conversation and its Remote Control link, and Activity says so. If Remote Control is still off 5 minutes after that, Activity and the card say how to switch it on (#152).

## 0.14.0 (2026-12-20)

- Fixed: when the `claude` CLI refuses to bring a babysat session back because its saved conversation is no longer on disk, CC Babysitter stops at that first answer and ends the babysitting, and Activity says why, instead of trying three times and leaving it Stuck behind a Try again that cannot work (#153).
- Fixed: when a background copy CC Babysitter had just started went away again, Activity could blame an earlier Claude Code update for it, and the next rescue could wait a minute for Claude Code for nothing. A rescue now forgets the version the session ran before (#146).
- Changed: a babysat session that you archive in Claude Desktop, while Desktop still runs it, is no longer brought back in the background. Its babysitting ends and Activity says why. CC Babysitter reads Desktop's own record of the session for this, only on macOS; when the record cannot be read, the session is brought back as before (#122).

## 0.13.0 (2026-12-19)

- Changed: when CC Babysitter isn't installed, the Claude Code plugin sends you to https://ccbabysitter.dev/#install, which gives the install command for each system, instead of giving the command itself. Anthropic's plugin directory does not list plugins that hand out an install command not pinned to a version and checksum. The plugin's description, its README and its docs page say so (#149).

## 0.12.0 (2026-11-14)

- Changed: the Claude Code plugin pre-approves nothing, so Claude Code asks before each `ccbabysitter` command it runs, as it does for other commands; "Yes, and don't ask again" covers a command in the project you are in. Anthropic's plugin directory takes pre-approved tools only from verified organizations. When the person declines a command, the plugin does not run it another way; it checks whether the computer is a laptop once in a conversation; and it never reads CC Babysitter's state folder. CC Babysitter itself does not change.
- Changed: the plugin's eval runner and its stand-in `ccbabysitter` moved out of the plugin folder, to `scripts/plugin-evals.sh` and `scripts/plugin-evals-fake.sh`; the plugin folder now ships no scripts.

## 0.11.2 (2026-11-14)

- Added: the Claude Code plugin's manifest links its privacy statement, the Privacy section of the plugin README, for Anthropic's plugin directory to show on its listing.

## 0.11.1 (2026-11-14)

- Changed: the Claude Code plugin's description, which Anthropic's plugin directory shows on its listing, now leads with what babysitting is for: walk away from a session and still reach it from your phone if its app closes or crashes, and on a server keep babysat sessions through SSH drops and reboots. It still says the plugin works only in Claude Code, and now also that, when CC Babysitter isn't installed yet, the plugin gives you the one command to install it.

## 0.11.0 (2026-11-14)

- Added: the Claude Code plugin carries what Anthropic's plugin directory reads for a listing: an icon made from the site's art, links to its docs page and to the issue tracker, and its own copy of the license, since whoever installs it gets only the plugin folder. Its description now says it works only in Claude Code, with CC Babysitter on the same computer, and its README says what the plugin and CC Babysitter connect to, what installing CC Babysitter downloads, and where to get help (#141).
- Changed: the Claude Code plugin no longer pre-approves `ccbabysitter` by its full path. Right after an install, until Claude Code starts again with the new PATH, the plugin runs it that way, and Claude Code now asks before each such command (#141).

## 0.10.0 (2026-11-14)

- Fixed: a background session goes on under the same short id when a new conversation is started in it, as with /clear. CC Babysitter took the job, now running the new conversation, for the babysat earlier one: each time Claude Code replaced the job's process, it resumed the earlier conversation beside it, which forked two copies it then had to stop and remove, and on a server auto-babysit adopted one of those copies. Now babysitting follows the job to the conversation it runs, or lets the earlier one go when the new one is babysat already, and a copy CC Babysitter removed is never adopted (#130).
- Fixed: when Claude Code refused to bring a babysat session back because it does not trust the session's folder, CC Babysitter tried twice more within 30 seconds before marking it stuck, and nothing said the session now ran nowhere. It now stops at the first refusal, and Activity says the session could not be brought back, is not running anywhere, and needs Claude Code's one-time OK for its folder (#131).
- Fixed: after bringing back a babysat background session whose saved options turn Remote Control on, such as after Claude Code stopped it for being idle, Activity could say "Remote Control is off" when its connection was only slower than 3 seconds. CC Babysitter now reads the saved options every time, waits the full 10 seconds for such a session, and says off only for a session whose saved options leave Remote Control off (#132).
- Fixed: bringing a session back could make a copy of it, which CC Babysitter then stopped and removed: when it resumed the session while Claude Code was still stopping it for being idle, or had only just started its own background service, or right after the computer woke, before Claude Code listed the sessions that run. It now waits for Claude Code in each case, and for a minute after a wake. The minute it leaves a session to Claude Code after an update counts only while the computer is awake. When the second try also makes a copy, Activity names both copies (#133).
- Fixed: when Claude Desktop quit to install an update and came back seconds later, the sessions it took down could be brought back with different reasons, such as "the session ended while Claude Desktop kept running" for some and "restarted for an update" for another, and without the one line for all of them. CC Babysitter now gives Desktop 10 seconds after its sessions go down, looks again, and gives every session that went down together the same reason (#134).
- Changed: runs of a Claude Desktop scheduled task that are not running are kept out of Not running, in a folded section of their own after it, and after Not running in `ccbabysitter list`, so a daily routine no longer pushes the conversations down. In `--json` such a run has both `scheduledTask` and `notRunning`. Runs and conversations are counted apart, up to 30 each, so runs never push a conversation off the list (#136).
- Fixed: on a Mac, the short wakes it makes while asleep each gave Activity another line about the same sleep, with the same start and a later end, five in one night. The line now waits until the Mac is really awake, and one line covers the whole sleep (#135).
- Changed: Activity keeps to lines a person can use. "resuming: agents listed ..." before each automatic resume and "cross-check disagreement ..." now go only to `log.txt` in the state folder. When `claude agents` stops answering, Activity says so once instead of every minute or so, and says when it answers again (#137).
- Added: the page names its machine, such as "build-box (Linux)", in its header and its tab's title, so the pages of a laptop and a server cannot be mixed up. `ccbabysitter status` prints it as Machine, and `status --json` adds `machine` and `system` (#119).
- Added: a troubleshooting entry for macOS notices that name ccbabysitter, such as "wants access to control" or "was prevented from modifying apps", which come from what a session brought back did, and what allowing one grants (#121).
- Changed: an empty Babysat list says the one thing that matters now. With the Claude Code CLI missing it says to install it, with a link to what to do, and while Claude Code is not logged in it gives `claude auth login` to copy, instead of asking for a session that could not start. New session says so too before a folder is typed. On a server, an empty Running list says to press New session, and a search that matches nothing offers Clear search (#118).
- Added: while a terminal is attached to a babysat session's background copy, as Open in Terminal leaves one, the In background card says so, and that the copy keeps running after that terminal closes. Before, the card looked as if the button had done nothing (#120).
- Added: Allow rescue, on a card whose folder Claude Code does not trust, and `ccbabysitter trust PATH`. On a computer with a display it opens a terminal in the folder with Claude Code running, so you only answer Yes; on a server it answers Yes itself. A session stuck on that folder comes back by itself within seconds of the folder being trusted, however the trust was given, or as soon as you open it in its app again; Try again stays on its card, as `ccbabysitter retry` does (#36, #131).

## 0.9.1 (2026-10-12)

- Fixed: after Claude Code updated itself, it replaced a background session's process on the old version with one on the new version, and CC Babysitter took a babysat session that was gone for that moment for one that had gone down. Its resume raced Claude Code, made a copy, and had to stop and remove it. A babysat background session that goes away on an older version than the one installed is now left to Claude Code for a minute, and Activity says why, such as "Claude Code updated from 2.1.295 to 2.1.296". A session still gone after that is brought back with that reason (#113).
- Fixed: after a restart of a Linux machine, every command could say "CC Babysitter is not running" while it ran, and the checks that refuse to act beside a running copy, such as `ccbabysitter reset`'s, could be fooled the same way. When the clock is synced after boot, Linux can report a process's start a second later or earlier, and the check of the copy that holds the lock allowed only a tenth of a second (#112).
- Fixed: a session started with New session or `ccbabysitter start` was logged as "adopted ... (automatic: server auto-babysit)", as if CC Babysitter had acted on its own. Activity now says it is babysitting the new session it started (#116).
- Fixed: Not running listed conversations with nothing in them, such as an empty file left by an earlier Claude Code run, as rows with no name or folder that could not be resumed. They are left out now (#117).
- Fixed: the ssh command a server prints to reach its page forwarded port 47391 on your computer, which CC Babysitter there may already use. ssh then quietly forwarded only part of it, and the browser showed your own computer's page instead of the server's. The command now uses port 47392 on your side when the server uses 47391, and the address to open uses it too. It listens on 127.0.0.1 alone and stops with an error when it cannot take that port, and it ends a connection that stopped answering. On a server, `ccbabysitter status` prints the command and the address again (#114).
- Changed: when a server's page loses its ssh connection, it says the connection to the server was lost and to run the ssh command again, instead of "Not running. Start CC Babysitter to reconnect.", since CC Babysitter is usually still running there. The server guide says plainly that the page works only while that connection is open (#115).

## 0.9.0 (2026-10-10)

- New: on a machine with no display, New session on the page and `ccbabysitter start PATH` start a babysat background session with Remote Control in a project folder. When Claude Code does not trust the folder yet, the page asks first and `start` wants `--trust`. Then CC Babysitter answers Claude Code's own question whether to trust the folder, and Claude Code records the trust itself (#87).
- Fixed: a session's model no longer shows as `<synthetic>` after it is resumed. Claude Code marks messages it writes itself that way, and the model shown is now the last one a model wrote (#98).
- New: a babysat background session that froze, busy waiting on the model for 20 minutes with no output, no change and no CPU use, is stopped with `claude stop`, which keeps the conversation, and started again in the background, and Activity says why. A session running a tool, waiting out a usage limit or a retry, or waiting on a question is never taken for frozen. Three freezes in two hours make it stuck, and Try again then stops the copy, while it is still frozen, so it is started again. A copy `claude stop` cannot stop is left as it is, and Activity says how to stop it by hand. A frozen session in a terminal or an app is left as it is, and its card, `show` and `list` say it is not responding (#94).
- Fixed: a background session's uptime counts from when the session started, not from when Claude Code started its process ahead of time, which could be hours earlier (#97).
- Fixed: `ccbabysitter retry` on a babysat session that is not stuck is refused and says so, with what the session is doing, instead of answering that it is babysitting it again and writing to Activity while nothing happened (#95).
- New: `ccbabysitter list` shows the page's Not running conversations last, under their own heading, and `show` and `activity` find them, with the command that starts one again. A word that names a running or babysat session still means that one (#96).
- Fixed: the page's note that Claude Code is not logged in now shows when it is not. The CLI exits with an error when nobody is logged in, which was read as no answer (#103).
- Changed: New session and `ccbabysitter start` start nothing while Claude Code is not logged in, and say so: such a session could reach neither the model nor Remote Control (#103).
- New: documentation at https://ccbabysitter.dev/docs/: a tutorial, how-to guides, every command made from the help pages, How it works made from the README, a troubleshooting entry for every warning and Activity error, and search. The README and `ccbabysitter help` point to it (#35).

## 0.8.0 (2026-10-09)

- Changed: on the In background card of a session that came from a terminal, or from no app it can go back to, the main button attaches to the background copy, which keeps running with Remote Control on: Open in Terminal where CC Babysitter can open a terminal, and Copy attach command where it cannot, such as on a server. End background copy, which ends the copy and gives the command to resume the session in any terminal, moves to the card's menu (#79).
- Fixed: the In background card's main button no longer waits for the browser to stretch its column to fill it, which could leave it the width of its label for a moment when its menu opened (#78).

## 0.7.0 (2026-10-08)

- Changed: Activity says why a babysat session went down, when CC Babysitter can tell, instead of "host process exited": Claude Desktop closed, closed and updated, or restarted for an update, with both versions; the session ended while Claude Desktop kept running; the computer restarted; VS Code, the session's terminal or its SSH connection closed; or the background copy ended. The Claude Desktop reasons need macOS or Windows. When several sessions went down together, one line says so as the first is brought back. Where nothing tells, the reason is "the process running it exited". The In background card gives the same reason, for example "At 22:11, Claude Desktop restarted for an update." (#68).
- Changed: the In background card's way back is one split button, such as Back to Desktop, with a menu for Open on claude.ai, Open in Terminal and Copy attach command that works with the keyboard and screen readers. The card and the Back to Desktop dialog say that Claude Desktop shows "Claude Code crashed" for the session while its background copy runs, and that Try again in Desktop picks it up after Back to Desktop (#50).
- Changed: `ccbabysitter uninstall` removes CC Babysitter completely, after saying what goes and asking: start at login, a copy still running, the state folder, the program, and on Windows its folder in the user Path. Babysat sessions keep running. `--yes` asks nothing, and `--keep-files` only removes start at login, as uninstall did before (#59).
- Changed: keep-awake stops idle sleep only, and a laptop set to sleep when its lid closes still sleeps then. Where closing the lid would put the computer to sleep, as macOS, Windows' power plan or Linux's logind says, the Babysit dialog, `ccbabysitter status` and the page's keep-awake pill now say it is kept awake while its lid is open, and the README explains it. When the computer slept while sessions were babysat, Activity says so once it is awake, with the time they could not be reached, for example "The computer slept because its lid was closed. Babysat sessions could not be reached from 08:52 to 09:04." The cause comes from macOS's power log; elsewhere the line names the sleep alone (#38).
- New: an About panel on the page, beside Settings. It has the version details to copy into a bug report, the update command for the system, and the ways to report a problem: by email to hello@ccbabysitter.dev, as a GitHub issue, or privately for a security problem. `ccbabysitter help version` and the README say the same (#54).

## 0.6.1 (2026-10-08)

- Changed: when Claude Code's daemon stops a background session that sat idle and CC Babysitter brings it back, Activity now gives the reason as "Claude Code stopped it after 8 hours idle" instead of "host process exited", which read like a crash (#49).
- Fixed: the Claude Code plugin could ask whether you had installed CC Babysitter without ever showing the install command, and after quitting CC Babysitter it offered a settings change that cannot work once it has quit. It now shows every command in the reply before asking, and offers `ccbabysitter uninstall` to stop CC Babysitter for good (#58).
- Fixed: after Back to Desktop, the next rescue of that session first passed `--remote-control`, which made the CLI fork a copy; CC Babysitter stopped and removed the copy and retried without flags, but Activity showed "resume forked a copy", and a copy that lived long enough left an empty Remote Control entry in Claude Desktop under Other. A session the CLI keeps a background job record for is now resumed without flags from the first try (#55).
- Fixed: the Back to Desktop dialog said Remote Control stays off until you switch it on in Desktop, but Desktop turns it back on by itself when it was on for that session before. The dialog now says so (#52).
- Fixed: on a machine without the `claude` CLI, Activity got "agents --json did not answer:" every minute with nothing after the colon. It now says once that the Claude Code CLI is not installed, and says it again only after the CLI has worked in between; when the CLI answers with nothing, the line gives its error (#40).

## 0.6.0 (2026-10-07)

- New: `ccbabysitter open` opens the page in your browser and prints no key, so an AI agent can run it. On a machine with no display it says how to connect instead.
- New: `ccbabysitter version --json` also says `headless`, true on a machine with no display.
- New: a Claude Code plugin. Install it with `/plugin install ccbabysitter --marketplace pejmanebrahimi/ccbabysitter` and say "babysit this session"; it also opens the page and answers questions about CC Babysitter.

## 0.5.2 (2026-10-06)

- Fixed: runs of a Claude Desktop scheduled task were listed as ordinary sessions, with a Babysit button, and could be babysat, though Desktop starts the task again on its schedule and a copy brought back could repeat its work. A run is now never babysat: the page lists runs apart, in a folded Scheduled task runs section with no Babysit button, `ccbabysitter list` prints them last under their own heading, `list --json` and `show --json` carry `scheduledTask`, and `ccbabysitter babysit` refuses one with the reason.

## 0.5.1 (2026-10-05)

- Fixed: the warning that a session would not come back showed for a session in a git worktree whose folder the claude CLI trusts through a folder above it, and could not be cleared. A worktree takes its trust from any folder above it; only a repository with a .git folder stops at its own folder.
- Fixed: on a Mac, the install script started CC Babysitter again after you had quit it, without opening the page. It now restarts it only when it runs in the background, as on Linux and Windows, and otherwise says how to start it.
- Fixed: after replacing an earlier version's login item, such as the Startup folder script on Windows, Activity said "Start at login was turned on outside CC Babysitter." It now says "Start at login kept on: CC Babysitter rewrote its login entry."

## 0.5.0 (2026-10-05)

CC Babysitter now runs in the background on Linux, macOS and Windows and starts again when you log in, so you can close the terminal you started it from.

- New: `ccbabysitter quit` and a Quit button in the page's settings stop CC Babysitter. Babysat sessions keep running, but nothing brings them back until you run `ccbabysitter` again. Activity says "asked to quit", followed by ", from the command line" when the command asked.
- Changed: on Linux, desktop and server alike, `ccbabysitter` starts CC Babysitter in the background through the systemd user manager and gives the terminal back. Start at login is turned on the first time, also for anyone upgrading, and stays off once you turn it off. Run `ccbabysitter --foreground` to keep it in the terminal instead. `--port` now only applies with `--foreground`.
- Changed: running `ccbabysitter` while it already runs in the background prints the start information again and opens the page.
- Changed: on a Linux desktop, CC Babysitter starts with the graphical session, so it sees the desktop. Turning start at login off keeps the systemd unit, so `ccbabysitter` can still start it; `ccbabysitter uninstall` removes it.
- Changed: the install script restarts a background copy that is already running on a Linux desktop, so it runs the new version.
- Changed: on macOS, `ccbabysitter` starts CC Babysitter in the background as a user LaunchAgent and gives the terminal back. Start at login is turned on the first time, also for anyone upgrading. Logging in no longer opens the page, and CC Babysitter starts again if it crashes. `ccbabysitter uninstall` now works on macOS: it stops the LaunchAgent and removes its plist. The install script restarts a LaunchAgent that is already running, so it runs the new version, and a login started by an earlier version's LaunchAgent runs the new binary as the background copy.
- Changed: on Windows, `ccbabysitter` starts `ccbabysitter-background.exe`, a copy of the program built to show no console window, which runs in the background, and gives the terminal back. Start at login is turned on the first time, also for anyone upgrading, as a per-user Run value that starts it with no window; it replaces the Startup folder script earlier versions wrote. The install script installs both programs, asks a running copy to quit before replacing them, and starts it again afterwards. `ccbabysitter uninstall` now works on Windows. Releases carry `ccbabysitter-background-windows-<arch>.exe` beside each Windows program.
- Changed: `ccbabysitter uninstall` forgets that start at login was turned on, so a later `ccbabysitter` turns it on again, as on a machine that never had CC Babysitter.
- Changed: when launchd or systemd starts CC Babysitter again after it stopped unexpectedly, Activity says "Started again by the system after CC Babysitter stopped unexpectedly." instead of "Started at login."
- Changed: on Windows, when the app CC Babysitter is started from keeps its programs in a job that forbids leaving it, the background copy is started through Explorer, so closing that app no longer ends it.
- Changed: a page that lost its key, such as the one `ccbabysitter` opened before CC Babysitter restarted, says to run `ccbabysitter` to open it again. When CC Babysitter is not running, every command says "Start it with: ccbabysitter", on a server too, where it named a systemctl command that fails after `ccbabysitter uninstall`.
- Fixed: the warning that a session could not be brought back missed folders inside a git repository whose trust came from a folder above it. The desktop app accepts that, but the Claude Code CLI, which brings sessions back, does not. The warning now follows the CLI and says what is at stake and the exact command to run: "Won't come back if its app closes. Claude Code needs a one-time OK to run on its own in this folder. In a terminal, run `cd <folder> && claude`, answer Yes, then exit."

## 0.4.2 (2026-10-03)

- Fixed: on a server, Activity said "Start at login was turned on outside CC Babysitter." right after installing, although CC Babysitter set up its own service. It now says "Set up as a service that starts at boot.", and a service turned off by hand is described as the service, not as start at login.
- Fixed: when a stray copy of a session could not be cleaned up, the page and Activity gave `claude stop X && claude rm X`, which Windows PowerShell 5.1 cannot run. They now give the two commands one after the other.

## 0.4.1 (2026-10-03)

- Fixed: the start-at-login files (the systemd unit on Linux, the LaunchAgent on macOS, the Startup script on Windows) are written so that a power cut right after `ccbabysitter install` or after turning on start at login can no longer leave them empty. An empty systemd unit counts as masked, so the service did not come back after that reboot.

## 0.4.0 (2026-10-03)

First public release, as a preview.

- Babysit a Claude Code session in a terminal, Claude Desktop or VS Code: if its app closes, crashes or is killed, the same session comes back in the background with Remote Control on, and the computer stays awake.
- On a Linux server, CC Babysitter runs as a service, so babysat sessions survive SSH drops and reboots, and new background sessions are babysat as soon as they start.
- One local page shows every Claude Code session on the machine, in any app, with its tokens and uptime. It is served on `127.0.0.1` and needs a key, which the address CC Babysitter prints includes.
- A command line for people and AI agents: `status`, `list`, `show`, `babysit`, `unbabysit`, `retry`, `stop`, `activity` and `settings`, with `--json`, and `self` for the session a command runs in.
- Install with one command on macOS, Linux or Windows, or with `go install`. Ready-built binaries for macOS, Linux and Windows on amd64 and arm64, with checksums and build provenance attestations.
- Open source under the MIT license.
