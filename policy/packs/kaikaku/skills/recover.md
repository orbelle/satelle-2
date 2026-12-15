+++
rubric = ["cause-unchanged", "no-regression", "wrong-station"]
+++

# Recover a repeated fault

This story was opened because one fault signature (a gate and its finding ids) recurred. The evidence section names the stories and the events.

Change the station that produced the fault so the same input stops at that station. Add a regression check that replays the original input. Do not treat an ordinary rejection inside the station's rounds as a process fault.
