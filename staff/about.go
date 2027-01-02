package staff

const Worker = "worker"

type About struct {
	Line string
	Does []string `json:",omitempty"`
	Not  []string `json:",omitempty"`
	Why  []string `json:",omitempty"`
}

var abouts = map[string]About{
	Lead: {
		Line: "catches what comes in, hands the work out and watches it",
		Does: []string{
			"One machine leads at a time. It hands each step and gate to a machine by the roles and the load of the machines.",
			"While it leads it does what only the machine that leads may do, whatever its roles are: a step with prime, the commands of a gate of look and of an item with no repository, and the command that applies the factory. Work of an agent is left out of that when none of its roles has any.",
			"It also takes the workflows and gates that the factory lists for the role lead.",
		},
		Not: []string{
			"It takes no other workflow or gate, unless another of its roles lists it.",
			"The role gives no right: the person of the machine needs the right manage, and the machine has to be joined with lead.",
		},
		Why: []string{
			"A factory has one in charge and never two, so that no work is handed out twice.",
			"A machine that hands work out can be kept free of other work.",
		},
	},
	Worker: {
		Line: "the name of every machine that is not the lead",
		Does: []string{
			"It takes the steps and gates that the lead hands it: those of the workflows and gates that its roles list, or of every workflow when it has no role.",
		},
		Not: []string{
			"It hands out no work.",
			"A machine that has roles without lead takes the lead only while no other machine can. One without roles can take it over when it is joined with lead. Whichever leads is then the lead and no worker.",
		},
		Why: []string{
			"Work goes to a machine that is fit for it, and the roles say for what it is.",
			"The program reads no role worker. A factory may choose that name for a role of its own, which then lists workflows as any other role does.",
		},
	},
}

func AboutRole(name string) (About, bool) {
	about, known := abouts[name]
	return about, known
}

func LeavesBy(duty string) []string {
	const never = "it never leads, whatever its roles are"
	switch duty {
	case Lead:
		return nil
	case Work:
		return []string{never}
	case Own:
		return []string{never, "it takes only steps of stories that its person contributes to", "it is given no secret of the factory"}
	}
	return []string{never, "it takes no work, whatever its roles are"}
}
