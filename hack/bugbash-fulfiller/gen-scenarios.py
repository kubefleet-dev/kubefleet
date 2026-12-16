#!/usr/bin/env python3
"""Writes scenarios.md: scenarios.preamble.md plus a catalog read from scenarios/*.sh.

The header comment of each script is "ID: story. Correct: behaviour." OVERRIDES holds the few whose
header is implementation notes."""
import pathlib, re, sys

ROOT = pathlib.Path(__file__).parent
GROUPS = [
    ("H", "Placement basics", "Placement without claims, to show that the rest of the system works."),
    ("E", "Placement edge cases", "Members, rollouts and drift around a placement policy."),
    ("F", "Fulfillment basics", "The main path from a missing cluster to a bound one."),
    ("FE", "Fulfillment edge cases", "Wrong classes, approvals, timeouts, limits and cleanup."),
    ("AH", "Adversarial: hub", "Outages, races and odd configuration on the hub side."),
    ("AV", "Adversarial: validation and permissions", "Writes that should be refused, and what happens if they are not."),
    ("AP", "Adversarial: provider", "Providers that fail, disagree or lose permissions."),
    ("C", "User stories", "What a user of the feature would do, written without looking at the code."),
    ("N", "More edge cases", "N1 to N12 denial, N13 to N26 taints, N27 to N35 deleted claims, N36 to N50 counts, limits, class edits and deletions, N51 to N58 recovery."),
]
OVERRIDES = {
    "H1": ("A policy places a ConfigMap and a Deployment on two `region=east` clusters.", "Both arrive on both east members and not on the west one, and deleting the policy removes them."),
    "H2": ("A cluster-wide policy has one selector that a member matches and one that none does.", "The first is served. The second gets a claim only once a default class exists, and deleting the policy removes the claim."),
    "H3": ("A Deployment is placed with an annotation instead of a policy.", "A policy is generated and the Deployment reaches the named clusters."),
    "H4": ("A change is rolled out with a canary stage that needs approval.", "The change reaches the canary first, and the rest only after approval."),
    "H5": ("A policy rolls out changes by itself, with a minimum wait between rollouts.", "A second change is held until the wait is over, then arrives everywhere."),
    "E1": ("A member is deleted while a policy places on all clusters, then created again.", "It rejoins, gets a new binding and the ConfigMap, and the policy is synchronized again."),
    "E2": ("A `ClusterResourcePlacement` and a `PlacementPolicy` place the same ConfigMap, in both orders.", "The first one keeps it, the second one reports the conflict, and neither disturbs the other."),
    "E3": ("A user without access to placement policies uses the placement annotation; reserved kinds are annotated too.", "The admission policies refuse what the user may not do."),
    "E5": ("A staged rollout and an automatic one compete, then the hub agent restarts mid-rollout.", "The automatic rollout waits for the staged one, and the change still arrives after the restart."),
    "E8": ("Someone edits, then deletes, a placed ConfigMap on a member.", "The hub's version is restored both times."),
    "E9": ("The member agent restarts right after a change on the hub.", "The change still reaches every member."),
    "F1": ("A policy asks for two clusters nobody has, with automatic approval.", "Two claims are served one at a time, two clusters join and are bound, and no claim is left."),
    "F2": ("The class needs manual approval.", "The claim waits without expiring until an approver approves it, then it is served."),
    "F3": ("A policy names no class and the fleet has a default one.", "The default class serves it."),
    "F4": ("A policy wants three east clusters and two exist.", "Both existing ones are used and one claim covers the third."),
    "F5": ("A cluster-wide policy needs a new cluster.", "It gets a claim and a cluster like a namespaced one."),
    "FE1": ("The policy names a class that does not exist.", "No claim is issued and the status says why. Creating the class is enough to unblock it."),
    "FE2": ("There is no default class, then there are two.", "No claim is issued in either case. With one default left, the claim is issued."),
    "FE3": ("Selectors a provider may not understand: an unknown label key, an expression, a property.", "KubeFleet issues the claim and leaves the judgement to the provider. Nothing is provisioned without approval."),
    "FE4": ("A user who can write claim status, but may not approve, tries to approve and to deny.", "Both are refused, and the approver succeeds."),
    "FE5": ("An approver denies a claim, then approves the same claim.", "While denied nothing is provisioned and the status says so. After approval it is served."),
    "FE6": ("No provider runs for the class.", "The approved claim expires as `PendingTimeout` and is kept as the record."),
    "FE7": ("The provider fails the claim for good.", "The claim is held and not retried. Correcting the selector, or deleting the claim, gives a fresh one."),
    "FE8": ("Deletions: a policy with an unapproved claim, a policy with a provisioned cluster, and the cluster itself.", "Claims go with their policy, and a policy that loses its cluster claims another."),
    "FE9": ("The provider accepts the claim and never finishes.", "The claim fails at `provisioningTimeout`."),
    "FE10": ("The cluster is registered but never joins.", "The claim expires as `JoinTimeout`, the cluster is removed and the claim is kept as the record."),
    "FE11": ("The new cluster joins but does not match the selector.", "The claim expires as `NotMatching` and is kept; the cluster stays a member and is not bound."),
    "FE12": ("Invalid classes, policies and claim edits are sent to the API server.", "All are refused."),
    "FE13": ("The class is deleted while a claim of it is in flight, then created again.", "The claim survives, the status says what is wrong, and re-creating the class lets it finish."),
    "FE14": ("More claims are wanted than the per-policy and fleet-wide limits allow.", "Both limits hold, the waiting policy says so, and it gets its claim when a slot frees up."),
    "AH12": ("Extreme but valid timers: retry after 1 second on a provider that always fails, and 1 second to accept a claim on a healthy one.", "The first keeps retrying, no faster than once a second. What happens to the second is recorded."),
    "AV8": ("A provider's identity writes to a claim of a class it does not serve.", "It cannot approve the claim. Whether it can fail it, and what else the example permissions allow, is recorded: the admission policy asks only for the update verb on claims, not for the class."),
    "AV10": ("Odd but accepted values, such as a default-class annotation of `True`, and tenant edits to a claim in flight.", "`True` with a capital letter is not a default, and the tenant can change neither the finalizer nor the cluster name."),
}
STEP = re.compile(r'\b(wait_for|hold_for)\s+(\S+)\s+"((?:[^"\\]|\\.)*)"|\b(expect_fail|pass)\s+"((?:[^"\\]|\\.)*)"')

def checks(text):
    seen, out = set(), []
    for m in STEP.finditer(re.sub(r"^\s*#.*$", "", text, flags=re.M)):
        step = (m.group(3) or m.group(5)).replace('\\"', '"').replace("|", "\\|")
        if step in seen: continue
        seen.add(step)
        kind, secs = m.group(1), m.group(2) or ""
        if "$" in step: sys.exit(f"a shell variable in a check: {step}")
        if kind and not secs.isdigit(): secs = None
        out.append(step + {"wait_for": f" (within {secs}s)", "hold_for": f" (for {secs}s)" if secs else " (for the whole window)"}.get(kind, " (refused)" if m.group(4) == "expect_fail" else ""))
    return out

def story(sid, text):
    if sid in OVERRIDES: return OVERRIDES[sid]
    head = []
    for line in text.splitlines()[1:]:
        if line.startswith("# Time limit:"): continue
        if line.startswith("#"): head.append(line.lstrip("# ").strip())
        elif head: break
    head = re.sub(rf"^{sid}:\s*", "", " ".join(head))
    what, sep, correct = head.partition("Correct:")
    if not sep: sys.exit(f"{sid}: no 'Correct:' in the header and no override")
    up = lambda s: s.strip()[:1].upper() + s.strip()[1:]
    return up(what), up(correct)

def main():
    helpers = {h: checks(re.search(rf"^{h}\(\) \{{.*?^\}}", (ROOT / "scenarios/edge.sh").read_text(), re.M | re.S).group()) for h in ("one_seeded", "registered")}
    files = {p.stem: p.read_text() for p in (ROOT / "scenarios").glob("*.sh") if re.fullmatch(r"[A-Z]+\d+", p.stem)}
    body, toc, total = [], [], 0
    for prefix, title, intro in GROUPS:
        ids = sorted((s for s in files if re.fullmatch(prefix + r"\d+", s)), key=lambda s: int(s[len(prefix):]))
        toc.append(f"| {title} | `{ids[0]}` to `{ids[-1]}` | {len(ids)} |")
        body += [f"### {title} ({len(ids)})", "", intro, ""]
        for sid in ids:
            what, correct = story(sid, files[sid])
            cs = [c for h, hc in helpers.items() if re.search(rf"^\s*{h} ", files[sid], re.M) for c in hc] + checks(files[sid])
            if not cs: sys.exit(f"{sid}: no checks found")
            total += len(cs)
            body += [f"**{sid}.** {what}", "", f"*Correct:* {correct}", "", "<details><summary>Checks</summary>", "", *[f"- {c}" for c in cs], "", "</details>", ""]
    n = len(re.findall(r"^\*\*", "\n".join(body), re.M))
    assert n == len(files), (n, len(files))
    out = (ROOT / "scenarios.preamble.md").read_text() + f"\n## Scenarios\n\n{len(files)} scenarios with {total} checks.\n\n| Group | IDs | Scenarios |\n|---|---|---|\n" + "\n".join(toc) + "\n\n" + "\n".join(body)
    (ROOT / "scenarios.md").write_text(out.rstrip() + "\n")
    print(f"{len(files)} scenarios, {total} checks")

main()
