const form = document.querySelector("form");
const title = document.querySelector("h1");
const promptText = document.querySelector("#prompt");
const results = document.querySelector("#results");
const tally = results.querySelector("ul");
const plans = [...form.querySelectorAll("label")].map(label => ({
  name: label.querySelector("span").firstChild.textContent,
  icon: label.querySelector("img"),
  input: label.querySelector("input"),
  votes: 0,
}));

function showResults(visible) {
  form.hidden = visible;
  results.hidden = !visible;
  title.textContent = visible ? "The votes so far" : "Weekend vote";
  title.focus();
}

form.addEventListener("submit", event => {
  event.preventDefault();
  const choice = plans.find(plan => plan.input.checked);
  if (!choice) return;
  choice.votes++;
  const total = plans.reduce((sum, plan) => sum + plan.votes, 0);
  tally.replaceChildren();
  for (const plan of plans) {
    const row = document.createElement("li");
    const label = document.createElement("span");
    const bar = document.createElement("progress");
    bar.max = total;
    bar.value = plan.votes;
    bar.setAttribute("aria-label", plan.name);
    label.append(plan.name, bar);
    row.append(plan.icon.cloneNode(), label, String(plan.votes));
    tally.append(row);
  }
  promptText.textContent = total === 1 ? "1 vote on this device" : total + " votes on this device";
  showResults(true);
});

document.querySelector("#next").addEventListener("click", () => {
  form.reset();
  promptText.textContent = "Pick a plan, then pass the phone.";
  showResults(false);
});
