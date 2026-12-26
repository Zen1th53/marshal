# Settings

Every setting is on one page, in the Web window and in the terminal window, and each is
changed by a click. Only a test command of your own is typed. What you change counts for all your projects. Where it can also have a
value of its own in one project, the page offers **Only in this project** at the setting.
The page has the history of the changes, and a way back to the default for each setting
and for all.

![The top of the Settings page](img/settings.png)

## Conversations

| Setting | What it does | At first |
|---|---|---|
| A new conversation starts with | The engine, its model and how hard it thinks. | Marshal decides |
| Permissions for new conversations and workers | The permission mode of each engine: what it may do without asking. **Workers, plans, reviews and the drawing of the map begin in it too.** Work that you order in a conversation keeps the mode of that conversation when it uses the same engine. With a mode that only reads, a worker asks at its first change. | The engine's own |
| Tell a new conversation what the project remembers | Whether the engine gets what was kept in the memory. With No, new workers do not get it either. | Yes |
| Services of your Claude account | Whether a conversation with Claude has the mail, drive and other services of your account. They can use many tokens. Workers never get them. It counts from the next conversation on. | No |

## Workers

| Setting | What it does | At first |
|---|---|---|
| Workers use | The engine, model and effort of workers. | As the conversation |
| Workers at the same time | How many work at once; the others wait for a place. | What this computer carries |
| Workers of one engine at the same time | The same for one engine, so that its limit lasts longer. | No limit of its own |
| Longest time for a worker | After it a worker is stopped. Its work is kept. | The usual time |
| Tell me when a worker is silent for | When you are told that a worker may hang. It is not stopped. | The usual time |
| Test command of this project | How Marshal tests this project. Only a project has it. | What Marshal finds |

## Look

| Setting | What it does | At first |
|---|---|---|
| Appearance | Dark, light or as the system. | As the system |
| Navigation in the Web window | A menu behind the M, or a rail of icons. | Menu from the M |
| Arrangement of the status line | A ready choice of its items: Usual, Little, Repository or Everything. | Usual |
| Status line | Its single items: which are shown, and in which order. | The usual items |
| Movement in the terminal window | Whether signs move there. | Yes |

## Marshal

| Setting | What it does | At first |
|---|---|---|
| Engines Marshal may use | One that is off is neither offered nor used. | All |
| Account of an engine | Which of your accounts it works with, from the next conversation or worker on. It is on the page only when an engine has more than one. | The usual one |
| Open the Web window when Marshal starts | Whether a browser opens by itself. | No |
| Call me when I look elsewhere | Whether the terminal calls you when a reply is done or a question waits. | Yes |
| Warn me when the computer is hot | Whether Marshal warns you. If the computer tells its temperature in degrees, you also choose from which temperature on (80 to 95 °C) and over which time it is measured (10 to 60 seconds). Marshal only warns; it holds no work back. | Yes |
| Look for a newer Marshal | Whether it asks for one by itself. With No it does so only when you click. | Yes |
| Send crash reports | Ask each time, always or never. When it asks, you see what is in the report before it goes. | Ask each time |

## Saved copies

At the bottom of **Settings** in the Web window (and under **Actions → Help and updates** in the terminal), **Saved copies** lets you back up and restore what Marshal keeps for this project — conversations, memory and the map — without touching your own repository files:

- Click **Save a copy now** to make a snapshot.
- On any saved copy, click **Bring it back** (Marshal saves a safety copy of your current state first), **Check it**, **Save it as a file**, or **Remove**.
- Click **Add a copy from a file** to import a snapshot file.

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
