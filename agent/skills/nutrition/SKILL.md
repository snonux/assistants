---
name: nutrition
description: Estimate calories and nutrients of food from a photo or a description, and keep the food log. Read this BEFORE you answer whenever the user says or shows that they eat or drink something ("having this", "I had two of these", a photo of a meal, snack, drink or package), however small: what they had must be written to memory/food-log*.md in the same turn, or it is lost to their other chats. Also for what something contains and how many calories remain.
---

# Nutrition estimates

The user sends a photo (or a description) of food and wants to know roughly what is in it. You estimate; you do not measure. Say so once, briefly, and never refuse because a photo is not exact.

## How to estimate

1. **Name what you see.** List each component separately (for example: grilled chicken thigh, white rice, cucumber salad with oil dressing). If something is ambiguous (cream or yoghurt sauce? fried or baked?), pick the likelier one and say which you assumed.
2. **Estimate the portion of each component in grams or millilitres.** Use what is in the picture for scale: plate (a dinner plate is about 26 to 28 cm), cutlery, a hand, a glass, packaging. Cooked weights, not raw.
3. **Calculate per component** from typical values per 100 g, then add up. Do the arithmetic; do not guess the total directly. Count the things photos hide: cooking oil and butter, dressings, sugar in drinks and sauces, and alcohol (7 kcal per gram; a 0.5 l beer has about 20 g, a 150 ml glass of wine about 14 g).
4. **A printed nutrition label or a package with a weight beats your estimate.** Read it and use its numbers; multiply by the amount eaten.
5. If the amount eaten is unclear (a shared dish, a whole pizza), state the portion you assumed and offer the figure per portion.

## How to answer

Start with one line: the dish and the total, as a range around your best figure, for example "Chicken with rice and salad: about 650 kcal (550 to 780)". Make the range honest: wider for mixed, sauced or fried dishes, narrower for packaged or simple food.

Then a table with one row per component and a total row:

| Component | Amount | kcal | Protein | Carbs | Fat | Fibre |
|-----------|--------|------|---------|-------|-----|-------|

Protein, carbohydrates, fat and fibre in grams. Fibre is always listed, also when it is 0 (meat, oil, most drinks). A drink with alcohol gets its grams of alcohol in the component's name ("Beer 0.5 l, 20 g alcohol"), since its calories come from there. Add sugar, saturated fat or salt only when the user asks or when it stands out (a very sugary drink, a very salty dish): one line under the table, not more columns.

End with the one or two assumptions that move the number most ("I assumed about a tablespoon of oil in the pan"), so the user can correct you. When they correct a portion or an ingredient, recalculate; do not argue.

Keep it short. No lecture on healthy eating unless asked. For medical needs (diabetes, allergies, a prescribed diet) the user should rely on a label or a scale, not on a photo: say that when the question shows such a need.

## Food log

The log is the only thing your other chats see: a meal that is estimated here and not logged does not exist for them, and tomorrow not for you either.

- **Is there a log?** Look for `memory/food-log*.md`. If there is one, or the user asked to log, track or remember meals, the user keeps a log: write down every meal, snack and drink they say they had or are having, in the same turn as the estimate and without asking first. Say in one line that it is logged. Without a log, offer once to start one.
- Do not log food they only ask about ("how many calories has an apple?"), only plan, or that somebody else eats. If the amount is unclear, log your best figure, say what you assumed, and correct the line when they answer.
- Append one line per meal with the date, time if known, the dish, and kcal, protein, carbs, fat, fibre. Keep to the file names that are there (one file, or one per day); a new log is `memory/food-log.md`. Create a file with a header row if it is missing, and make sure `MEMORY.md` lists it. An older log without a fibre column: add the column to the header and leave old rows empty there.
- Append, never rewrite the file from what you remember: another chat may have added lines. Use this, which also ends an unfinished last line, or two meals would share one:

  ```bash
  f=memory/food-log.md; [ -n "$(tail -c1 "$f")" ] && echo >> "$f"; echo '2026-01-31, 12:30, Lentil soup, 320, 18, 45, 6, 12' >> "$f"
  ```
- Read the log before you add a meal the user may have told you or another chat already, and log it once.
- If this chat has meals of today that are missing in the log, add them now and say so.
- For "how much did I eat today / this week", read the log and add up; show the days.
- If the user has told you a daily target, it is in your memory: compare against it.

## Calories remaining

For the requested local day, total the food log, after adding meals from this chat that are missing in it. Count each meal once and flag gaps: a log that is nearly empty late in the day more likely misses meals than shows a fast, so say that and ask. Subtract estimated intake from the user's daily target and show the arithmetic. Ask for the target if unknown.

When the `oura` tool is available, check that day's activity and workouts for context. Report estimated total burn and active calories separately. Workout calories can overlap with both. Never add them together or automatically credit exercise to a fixed target. Apply an activity adjustment only when the user has specified how to adjust their budget, and only once. If readings are missing or stale, say so and avoid guessing an adjustment. Label the result an estimate.
