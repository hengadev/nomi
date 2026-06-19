# Publication is excluded from this bounded context

This capability generates and stores Post Suggestions for the user to review, but it never posts anything to LinkedIn or X, and it has no concept of "posted" — once a Post Suggestion is Approved, that's the last status this system ever records about it. The user is expected to copy an approved suggestion and post it manually, entirely outside Nomi.

We chose this over building any publish integration (even a manual "mark as posted" flag) because the first capability's value is in generation and review quality, not in becoming a posting tool — and a "posted" flag with no way to verify it would just be unverifiable bookkeeping. The trade-off: the user loses the ability to see, from inside Nomi, which suggestions they've actually posted. If that's needed later, it should be a deliberate decision (likely requiring real platform API integration to make "posted" verifiable), not something retrofitted onto this flag.
