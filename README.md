# zhongkui

zhongkui verifies code written by AI agents: evidence that every acceptance criterion works, and that the structure hasn't drifted.

See [docs/brief.md](docs/brief.md) for what it is, who it is for, and what it will not do. Work in progress: there is nothing to install yet.

## Why "zhongkui"

Zhong Kui (钟馗, Zhōng Kuí) is the ghost catcher of Chinese folklore. In the best-known story, Emperor Xuanzong of Tang lay ill and dreamed that a small demon was stealing from his palace, until a fierce, bearded figure in an official's robe seized it. The figure said he was Zhong Kui and had sworn to rid the world of demons. The emperor woke up cured and had the painter Wu Daozi paint what he had seen. Ever since, people have hung Zhong Kui's portrait on their doors, especially around the New Year and the Dragon Boat Festival, to keep evil out.

Code written by agents has small demons of its own. It looks tidy and passes its own tests, yet a test may check nothing, an error may be swallowed, logic may be copied instead of reused, or a change may wander into unrelated code. They are easy to miss when a pull request looks this polished.

zhongkui guards the door the same way. It doesn't write the code; it decides what gets in. Its hard checks can't be talked out of a verdict, and its acceptance review asks for evidence that every criterion really works.

The command is `zk`, short for zhongkui.

## Development

You need Nix with flakes enabled, and Git 2.54 or newer. Run `nix develop` to get the tools this repository uses. Entering it also registers a pre-push hook, run by [hk](https://hk.jdx.dev). It scans every push for secrets. When a push changes anything besides documentation, it also runs the linter and the tests on the commit being pushed. Format code with `golangci-lint fmt`.
