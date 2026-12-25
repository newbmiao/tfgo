package browser

import (
	"fmt"
	"path/filepath"

	cd "github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

const search = "input[type=search]"
const detailed = "label:has([value=detailed])"

func (b browser) review(name, plan string) {
	path := filepath.Join(b.root, name+".html")
	b.run(plan, "review", "-o", path)
	b.open(path)
}

func (b browser) dependencies() {
	b.review("modules", `{"planned_values":{},"configuration":{"root_module":{"module_calls":{
 "network":{"module":{"resources":[{"address":"demo_pool.main"}],"outputs":{"id":{"expression":{"references":["demo_pool.main.id"]}}}}},
 "app":{"expressions":{"pool":{"references":["module.network.id","module.network"]}},"module":{"resources":[{"address":"demo_node.main","expressions":{"pool_id":{"references":["var.pool"]}}}]}}
 }}}, "resource_changes":[
 {"address":"module.network.demo_pool.main","change":{"actions":["create"],"after":{"name":"pool"}}},
 {"address":"module.app.demo_node.main","change":{"actions":["create"],"after":{"name":"node"}}}
 ]}`)
	b.count(".resource", 2)
	b.count(".deps a", 1)
	b.click(".group > summary:has(.deps) .trace")
	b.contains(".deps a", "module.network.demo_pool.main")
	b.click(".deps a")
	b.count("[data-relation=downstream]", 1)

	b.review("dependencies", `{
 "planned_values":{},
 "configuration":{"root_module":{"resources":[{"address":"demo_domain.demo"},{"address":"demo_route.demo",
 "expressions":{"domain_ids":{"references":["demo_domain.demo","demo_domain.demo.id"]}}}]}},
 "resource_changes":[
 {"address":"demo_domain.demo[\"instance-key\"]","change":{"actions":["create"],"after":{"name":"public-domain"}}},
 {"type":"demo_route","address":"demo_route.demo[\"instance-key\"]","change":{"actions":["create"],"after":{"name":"public-route","https_redirect_enabled":true,"patterns_to_match":["/PRIVATE/*","/second/*","/api/*"],"forwarding_protocol":"HttpsOnly"},"after_sensitive":{"patterns_to_match":[true,false,false]}}}
 ]}`)
	b.check(`/demo_domain.*\+1/s.test(document.querySelector("main > .group > summary").innerText)`)
	b.count(".resource", 2)
	b.count(".deps a", 1)
	b.check(`Array.from(document.querySelectorAll(".trace"),el=>el.textContent).join("|")==="1demo_domain|2demo_route"`)
	b.shown(".deps", 0)
	b.shown(".description", 2)
	b.check(`Array.from(document.querySelectorAll(".description")).some(el=>el.textContent.includes("forwarding_protocol"))`)
	b.click(".group > summary:has(.deps) .trace")
	b.count("[data-relation=upstream]", 1)
	b.check(`/demo_route.*Depends on.*demo_domain/s.test(document.querySelector(".group > summary:has(.deps)").innerText)`)
	b.fill(search, "public-route")
	b.shown(".resource", 1)
	b.click(".deps a")
	b.contains(".group:target[open] > summary", "demo_domain")
	b.count("[data-relation=downstream]", 1)
	b.do(cd.KeyEvent(kb.Escape))
	b.count("[data-relation]", 0)
	b.click(detailed)
	b.shown(".deps", 1)
	b.shown(".description", 0)
	b.shown(".resource", 2)
	b.masked()
}

func (b browser) restore(field, row string) {
	b.fill(field, "demo")
	b.click(row + ":not([hidden]) > summary")
	if row == "#runs" {
		b.click("#runs details summary")
	}
	b.do(cd.Reload())
	b.check(fmt.Sprintf("document.querySelector(%q).value==='demo'", field))
	b.shown(row+"[open]", 1)
	if row == "#runs" {
		b.count("#runs details[open]", 1)
	} else {
		b.shown(row, 1)
		b.contains(row+"[open]", "demo")
	}
	b.check(`!JSON.stringify(sessionStorage).includes("PRIVATE")`)
}

func (b browser) changes() {
	const change = `"after_sensitive":{"password":true},"after_unknown":{"id":true},"after":{"password":"PRIVATE","rules":[{"name":"rule-example","priority":42}]}`
	b.review("review", `{"planned_values":{},"complete":false,"resource_changes":[
 {"address":"terraform_data.demo","change":{"actions":["delete","create"],`+change+`}},
 {"address":"terraform_data.other","change":{"actions":["create"],`+change+`}}]}`)
	b.count(".group[open]", 2)
	b.check(`/terraform_data.*±1.*\+1/s.test(document.querySelector("main").innerText)`)
	b.count(".resource[open]", 0)
	b.count("[value=compact]:checked", 1)
	b.click(detailed)
	b.shown(".resource[open] .field-values .computed", 1)
	b.shown(".full", 2)
	b.count(".tf-badge.warn", 1)
	b.count(".tf-badge.ok", 1)
	b.layout(".resource, .group > summary")
	b.do(cd.Reload())
	b.count("[value=detailed]:checked", 1)
	b.shown(".resource[open] .field-values .computed", 1)
	b.count("#expand", 0)
	b.count(".resource[open]", 2)
	b.shown(".full", 2)
	b.click("label:has([value=compact])")
	b.shown(".brief", 2)
	b.shown(".description", 2)
	b.count(".resource[open]", 0)
	b.restore(search, "details.resource")
	b.contains(".resource[open]", "rules[0].name")
	b.contains(".resource[open]", "rule-example")
	b.contains(".notice", "incomplete")
	b.fill(search, "")
	b.fill("select", "delete → create")
	b.shown(".resource", 1)
	b.click("#pending")
	b.click(".resource:not([hidden]) button")
	b.shown(".resource", 0)
	b.do(cd.Reload())
	b.check(`document.querySelector("select").value==="delete → create"`)
	b.count("#pending:checked", 1)
	b.contains("[role=status]", "1 of 2 reviewed")
	b.click("#pending")
	b.click(".resource:not([hidden]) button")
	b.contains("[role=status]", "0 of 2 reviewed")
	b.masked()
}
