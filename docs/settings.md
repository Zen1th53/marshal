# Settings

> This page covers [unreleased 1.1.0 on `main`](README.md). The installer gives you 1.0.8.

Open **Settings** in either window. Most settings apply to all projects unless you choose
**Only in this project** where offered. **Test command of this project** always applies
only to the current project. You can enter your own test command.
You can view the history of changes and restore the defaults for one setting or all of them.

![The top of the Settings page](img/settings.png)

## Conversations

| Setting | What it does | At first |
|---|---|---|
| A new conversation starts with | The engine, its model and how hard it thinks. A model you choose later in a conversation takes its place for the next ones in that project, until you change this setting. | Marshal decides |
| Permissions for new conversations and workers | The permission mode of each engine: what it may do without asking. **Workers, plans, reviews and the drawing of the map begin in it too.** Work that you order in a conversation keeps the mode of that conversation when it uses the same engine. With a mode that only reads, a worker asks at its first change. | The engine's own |
| Tell a new conversation what the project remembers | Whether new conversations and workers receive a selection of kept memories. | Yes |
| Services of your Claude account | Whether a conversation with Claude has the mail, drive and other services of your account. They can use many tokens. Workers never get them. It counts from the next conversation on. | No |

## Workers

| Setting | What it does | At first |
|---|---|---|
| Workers use | The engine, model and effort of workers. | As the conversation |
| Workers at the same time | How many work at once; the others wait for a place. | What this computer carries |
| Workers of one engine at the same time | The same for one engine, so that its limit lasts longer. | No limit of its own |
| Longest time for a worker | After it a worker is stopped. Its work is kept. | The usual time |
| Tell me when a worker is silent for | When you are told that a worker may hang. It is not stopped. | The usual time |
| Test command of this project | How Marshal tests the current project. | What Marshal finds |

## Look

| Setting | What it does | At first |
|---|---|---|
| Appearance | Dark, light or as the system. | As the system |
| Navigation in the Web window | A menu behind the M, or a rail of icons. | Menu from the M |
| Arrangement of the status line | For the bottom bar of the terminal window. A ready choice of its items: Usual, Little, Repository or Everything. | Usual |
| Status line | The single items of that bar: which are shown, and in which order. | The usual items |
| Movement in the terminal window | Whether signs move there. | Yes |

## Marshal

The [build described in Getting started](getting-started.md#build-110-from-main) identifies itself as `dev`. It has no default destination for reports. If you check for updates, Marshal explains that this build cannot update itself.

| Setting | What it does | At first |
|---|---|---|
| Engines Marshal may use | One that is off is neither offered nor used. | All |
| Account of an engine | Which of your accounts it works with, from the next conversation or worker on. It is on the page only when an engine has more than one. | The usual one |
| Open the Web window when Marshal starts | Whether a browser opens by itself. | No |
| Call me when I look elsewhere | Whether the terminal calls you when a reply is done or a question waits. | Yes |
| Warn me when the computer is hot | Whether Marshal warns you. If the computer tells its temperature in degrees, you also choose from which temperature on (80 to 95 °C) and over which time it is measured (10 to 60 seconds). Marshal only warns; it holds no work back. | Yes |
| Look for a newer Marshal | Whether it asks for one by itself. With No it does so only when you click. | Yes |
| Send crash reports | Ask each time, always or never. When it asks, you see what is in the report before it goes. | Ask each time |

**Remove Marshal from this computer** stands at the end of the page and asks once. It does nothing while work runs here or while Marshal is open in another project. From your confirmation on, no window takes new work; if the removal fails, both say why and take work again. At the end the page says that Marshal was removed. See [what it removes and what stays](install.md).

## A setting that Marshal does not know

When a saved choice comes from a newer Marshal or cannot be understood, Settings says so and offers **Replace with default** for it.

## Saved copies

**Saved copies** backs up and restores conversations, memory and the map for this project. Your repository files stay as they are. On the Web, scroll to the bottom of **Settings**.

- Click **Save a copy now** to make a snapshot.
- On any saved copy, click **Bring it back** (Marshal saves a safety copy of your current state first), **Check it**, **Save it as a file**, or **Remove**. What you have [forgotten](memory.md) since the copy was made stays forgotten.
- Click **Add a copy from a file** to import a snapshot file.

In the terminal, open **Actions → Help and updates → Saved copies of what Marshal keeps**. Select a copy for **Bring it back**, **Is it whole?**, **Save it as a file, for another disk or computer** or **Remove it**.

## For one start

These variables of the environment count for the Marshal that is started with them:

| Variable | What it does |
|---|---|
| `MARSHAL_WEB_OPEN=0` | Opens no browser, whatever the setting says. |
| `MARSHAL_WEB_ADDR=127.0.0.1:8080` | Serves the page at this port. Other addresses than this computer's own are refused. |
| `MARSHAL_STATE_DIR=<folder>` | Keeps everything in this folder. |
| `MARSHAL_NO_UPDATE_CHECK=1` | Asks for no newer version by itself. |
| `MARSHAL_CLOUD_ENDPOINT=off` | Sends no report. |
| `MARSHAL_REDUCED_MOTION=1` | Moves nothing in the terminal window. |
