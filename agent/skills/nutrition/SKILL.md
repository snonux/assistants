---
name: nutrition
description: Estimate calories and nutrients of food from a photo or a description, and keep a food log. Use when the user sends a picture of a meal, dish, snack, drink or food package, or asks what something they ate contains or how many calories remain.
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

Only when the user asks you to log, track or remember meals:

- Append one line per meal to `memory/food-log.md` with the date, time if known, the dish, and kcal, protein, carbs, fat, fibre. Create the file with a header row if it is missing, and make sure `MEMORY.md` lists it. An older log without a fibre column: add the column to the header and leave old rows empty there.
- For "how much did I eat today / this week", read the log and add up; show the days.
- If the user has told you a daily target, it is in your memory: compare against it.

## Calories remaining

For the requested local day, total the food log and any meals the user has reported but hasn't logged. Count each meal once and flag gaps. Subtract estimated intake from the user's daily target and show the arithmetic. Ask for the target if unknown.

When the `oura` tool is available, check that day's activity and workouts for context. Report estimated total burn and active calories separately. Workout calories can overlap with both. Never add them together or automatically credit exercise to a fixed target. Apply an activity adjustment only when the user has specified how to adjust their budget, and only once. If readings are missing or stale, say so and avoid guessing an adjustment. Label the result an estimate.
