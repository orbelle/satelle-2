package pages

import (
	"cmp"
	"html/template"
	"net/url"
	"strconv"
	"strings"
)

var harmless = strings.NewReplacer("\x00", "\uFFFD", `"`, "&#34;", "&", "&amp;", "'", "&#39;", "+", "&#43;", "<", "&lt;", ">", "&gt;")

type names [][]chip

type shape struct{ strings.Builder }

func (s *shape) tags(all ...string) {
	for _, one := range all {
		s.WriteString(one)
	}
}

func (s *shape) says(text string) { harmless.WriteString(s, text) }

func (s *shape) has(name, value string) {
	s.tags(" ", name, `="`)
	s.says(value)
	s.tags(`"`)
}

func (s *shape) leads(href string) {
	to, err := url.Parse(href)
	if err != nil || to.Scheme != "" && to.Scheme != "http" && to.Scheme != "https" {
		to = &url.URL{Fragment: "unsafe"}
	}
	s.has("href", to.String())
}

func (s *shape) html() template.HTML { return template.HTML(s.String()) }

func (s *shape) id(id string) {
	s.tags("<span")
	s.has("data-id", id)
	s.tags(">")
	s.says(id)
	s.tags("</span>")
}

func (s *shape) aged(c *cell) {
	at := c.Ago.UTC()
	s.tags("<time data-ago")
	if c.Seen != 0 {
		s.has("data-seen", strconv.FormatInt(c.Seen, 10))
	}
	s.has("datetime", at.Format("2006-01-02T15:04:05Z"))
	s.has("title", at.Format("2006-01-02 15:04")+" UTC")
	s.tags(">")
	s.says(c.Age)
	s.tags("</time>")
}

func (s *shape) presses(c *chip) {
	s.has("name", c.Name)
	s.has("value", c.Value)
	s.has("form", c.Form)
}

func (s *shape) chip(c *chip) {
	tag := "span"
	switch {
	case c.ID != "":
	case c.Href != "":
		tag = "a"
	case c.Form != "":
		tag = "button"
	}
	s.tags("<", tag)
	s.has("class", cmp.Or(c.Look, "chip")+" "+c.Class)
	if c.ID != "" {
		by := "button"
		if c.Href != "" {
			by = "a"
		}
		if s.tags("><", by); c.Href != "" {
			s.leads(c.Href)
		} else {
			s.presses(c)
		}
		s.tags("><b>")
		s.says(c.Key)
		s.tags("</b></", by, ">:")
		s.id(c.ID)
		s.tags("</span>")
		return
	}
	switch tag {
	case "a":
		s.leads(c.Href)
	case "button":
		s.presses(c)
	}
	if c.Whole != "" {
		s.has("title", c.Whole)
	}
	if s.tags(">"); c.Key != "" {
		s.tags("<b>")
		s.says(c.Key)
		s.tags("</b>:")
	}
	if s.says(c.Text); c.Aged != nil {
		s.aged(c.Aged)
	}
	s.tags("</", tag, ">")
}

func (s *shape) names(all names) {
	for i, name := range all {
		if i != 0 {
			s.tags(", ")
		}
		s.tags(`<span class="one">`)
		for j := range name {
			if j != 0 {
				s.tags("@")
			}
			if name[j].Works {
				s.tags(`<span class="works" role="img" aria-label="works on it now" title="works on it now">●</span>`)
			}
			s.chip(&name[j])
		}
		s.tags("</span>")
	}
}

func (s *shape) cell(c *cell) {
	if c.Tone != "" {
		s.tags("<span")
		s.has("class", "dot "+c.Tone)
		s.tags(` role="img"`)
		s.has("aria-label", c.Text)
		s.has("title", c.Text)
		s.tags("></span>")
	} else {
		if len(c.Lights) != 0 {
			s.tags(`<span class="meter" aria-hidden="true">`)
			for _, l := range c.Lights {
				s.tags("<span")
				s.has("class", "seg-"+l.Level)
				s.tags(">")
				s.says(l.Blocks)
				s.tags("</span>")
			}
			s.tags("</span> ")
		}
		switch {
		case c.ID != "":
			s.id(c.ID)
		case c.Href != "":
			s.tags("<a")
			s.leads(c.Href)
			s.tags(">")
			s.says(c.Text)
			s.tags("</a>")
		case c.Alert != "":
			s.tags("<span")
			s.has("class", c.Alert)
			s.tags(">")
			s.says(c.Text)
			s.tags("</span>")
		default:
			s.says(c.Text)
		}
	}
	s.names(c.Names)
	for i := range c.Chips {
		if i != 0 {
			s.tags(" ")
		}
		s.chip(&c.Chips[i])
	}
	if !c.Ago.IsZero() {
		s.aged(c)
	} else if c.Age != "" {
		s.tags("<time>")
		s.says(c.Age)
		s.tags("</time>")
	}
	s.says(c.After)
}

func (s *shape) under(all []cell) {
	for i := range all {
		if s.tags("<span"); all[i].Class != "" {
			s.has("class", all[i].Class)
		}
		s.tags(">")
		s.cell(&all[i])
		s.tags("</span> ")
	}
}

func (c chip) Shown() template.HTML {
	var s shape
	s.chip(&c)
	return s.html()
}

func (n names) Shown() template.HTML {
	var s shape
	s.names(n)
	return s.html()
}

func (c cell) Shown() template.HTML {
	var s shape
	s.cell(&c)
	return s.html()
}

func (r row) Below() template.HTML {
	var s shape
	if len(r.Stands)+len(r.Under) == 0 {
		return ""
	}
	if s.tags(`<div class="under"><div>`); len(r.Stands) != 0 {
		s.tags(`<span class="standing">`)
		s.under(r.Stands)
		s.tags("</span> ")
	}
	s.under(r.Under)
	for i := range r.Tags {
		s.chip(&r.Tags[i])
		s.tags(" ")
	}
	s.tags("</div></div>")
	return s.html()
}
