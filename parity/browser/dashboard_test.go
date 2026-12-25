package browser

import (
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/cdproto/input"
	cd "github.com/chromedp/chromedp"
)

func (b browser) reports() {
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	day := now.Format(time.DateOnly)
	path := "tf/tmp/runs/" + day + ".jsonl"
	var runs strings.Builder
	for _, stack := range []string{"demo", "other"} {
		b.write("base/"+stack+"/main.tf", "")
		fmt.Fprintf(&runs, `{"version":3,"runId":%[1]q,"timestamp":%[2]q,"layer":"base","stack":%[1]q,"command":"apply","source":"menu","outcome":"PARTIAL","exitCode":1,"execution":[{"address":"terraform_data.sample[\"PRIVATE\"]","action":"create","status":"SUCCESS"},{"address":"terraform_data.swap","action":"delete","status":"FAILED"}],"durationMs":{"total":2000,"terraform":1900},"planId":"abc123456789","changes":{"create":["terraform_data.sample[\"PRIVATE\"]"]}}
`, stack, stamp)
	}
	b.write(path, runs.String())
	b.open(b.run("", "logs", "--web"))
	b.restore("#stack", "details")
	b.click("button[type=reset]")
	b.shown("details", 2)
	b.do(cd.Reload())
	b.check(`document.querySelector("#stack").value===""`)
	b.shown("details", 2)
	b.run("", "logs", "--stack", "other", "--web")
	b.do(cd.Reload())
	b.count("details[open]", 0)
	b.open(b.run("", "dashboard", "--offline"))
	b.restore("#find", "#runs")

	address := b.serve()
	if b.run("", "dashboard", "--no-open") != address {
		b.Fatal("dashboard did not reuse session")
	}
	filtered := b.run("", "dashboard", "--stack", "demo", "--no-open")
	if !strings.HasPrefix(filtered, address+"?") {
		b.Fatal("stack filter did not reuse session")
	}
	b.open(filtered)
	b.count("#runs details", 1)
	b.check(`getComputedStyle(document.querySelector("nav .on")).backgroundColor==="rgb(123, 66, 188)"`)
	b.check(`Array.from(document.querySelectorAll("aside strong svg path"),el=>getComputedStyle(el).fill).join("|")==="rgb(217, 186, 255)|rgb(123, 66, 188)"`)
	_, err := cd.RunResponse(b.ctx, cd.Click(cd.CSS(`a[href*="history.html"]`)))
	b.must(err)
	b.count("details", 1)
	b.open(address)
	b.fill("#find", "demo")
	b.click("#runs > summary")
	b.click("#runs details summary")
	b.write("tmp/executions/tf/"+day+".log", stamp+"  NO_CHANGE  tf b demo apply  total=1s tf=1s  [terminal]\n")
	b.write("base/demo/backend.hcl", `path = "terraform.tfstate"`)
	const state = "base/demo/terraform.tfstate"
	const data = `{"version":4,"outputs":{"updated":{"type":"string","value":"PRIVATE","sensitive":true}},"resources":[]}`
	b.write(state, data)
	b.write("tf/tmp/plans/base.demo.apply.20261224-123456.abc123456789.review.html", `<meta name="review-id" content="abc123456789"><details open>terraform_data.sample</details>`)
	b.do(cd.Reload())
	b.check(`document.querySelector("#find").value==="demo"`)
	b.count("#runs details[open]", 1)
	b.contains("#runs .run-line", "NO_CHANGE")
	b.count("#runs .run-line summary", 0)
	b.count("#runs details", 1)
	b.contains("#runs details", "terraform_data.sample[*]")
	b.contains("#runs details", "Apply ✓1 ✗1")
	b.contains("#runs code.failed", "FAILED delete terraform_data.swap")
	b.count("#runs .tf-badge.warn", 1)
	b.click("#reviews > summary")
	b.layout("#runs details summary, #reviews a, #runs .run-line")
	const stale = `JSON.parse(document.querySelector("#inventory").textContent)["base/demo"].base.stale`
	b.write(state, "{")
	b.do(cd.Reload())
	b.check(stale + "===true")
	b.write(state, data)
	b.do(cd.Reload())
	b.check(stale + "===undefined")
	b.fill("#find", "demo swap failed")
	b.count("#runs details", 1)
	b.fill("#find", "demo")
	b.contains("#inventory", "updated")
	b.masked()
	link, err := cd.Run(b.ctx, cd.Evaluate[string](`document.querySelector("#reviews a").href`))
	b.must(err)
	b.open(link)
	b.contains("details", "terraform_data.sample")
	b.masked()
	b.open(strings.TrimSuffix(address, "index.html") + "history.html")
	b.count("details", 2)
	b.count(".run-line", 1)
	b.shown("details:not([open]) > summary a.tf-link", 1)
	b.check(`document.querySelector("summary a.tf-link").href===document.querySelector("summary a.tf-link").baseURI.replace("history.html","review/base.demo.apply.20261224-123456.abc123456789.review.html")`)
	b.fill("#resource", "FAILED delete")
	b.shown("details", 2)
	b.fill("#resource", "")
	common := `{"version":2,"timestamp":"` + stamp + `","layer":"infra","stack":"web","environment":"test","command":"plan","args":["-var=PRIVATE"],`
	runs.WriteString(common + `"runId":"first","source":"agent","outcome":"CHANGES","exitCode":2,"durationMs":{"total":1000,"terraform":950,"plan":950},"planId":"dddddddddddd","changes":{"create":2,"update":0,"delete":0,"replace":1}}
`)
	runs.WriteString(common + `"runId":"second","source":"cli","outcome":"FAILED","exitCode":1,"durationMs":{"total":3000,"terraform":2900,"init":2900}}
`)
	b.write(path, runs.String())
	b.do(cd.Reload())
	const stats = "Avg 2.00s · P95 3.00s"
	b.contains("#count", stats)
	b.fill("#source", "agent")
	b.check(`document.querySelector("#count").innerText==="1 run"`)
	b.check(visible(".run-line") + `[0].innerText.includes("Plan +2 ±1")`)
	b.shown("details", 0)
	b.open(address)
	b.fill("#find", "web")
	b.contains("#runs > summary", stats)
	b.fill("#find", "agent")
	b.count("#runs .run-line", 1)
	b.contains("#runs .run-line", "1.00s · agent")
	b.check(`document.querySelector("#runs .run-line [title]").title.includes("plan=0.95s exit=2")`)
	b.masked()
	// Outputs share the UI list with resources but must not shift graph indexes.
	b.write("base/other/backend.hcl", `path = "terraform.tfstate"`)
	b.write("base/other/terraform.tfstate", `{"version":4,"resources":[{"mode":"managed","type":"demo_item","name":"main","instances":[{"attributes":{"id":"root","name":"rootnode"}},{"attributes":{"id":"shared","subject":{"id":"shared"},"name":"bindingnode"}},{"attributes":{"id":"child","name":"childnode","parent_id":"root"}}]}]}`)
	b.write(state, strings.Replace(data, `"resources":[]`, `"resources":[{"mode":"managed","type":"demo_item","name":"main","instances":[{"attributes":{"name":"leafnode","shared_id":"shared","root_id":"root","nested":[{"child_ids":["child"]}]}}]}]`, 1))
	b.do(cd.Reload())
	b.fill("#find", "leafnode")
	b.click(`tr:has(td[title="leafnode"])`)
	b.contains(".detail-title", "Resource details")
	b.shown(".graph-node", 3)
	b.shown(".relations", 0)
	b.click(`.center [data-action="collapse"]`)
	b.count(".graph-node", 1)
	b.click(`[data-view="in"]`)
	b.do(cd.Evaluate[cd.Void](`window.savedZoom=document.querySelector(".graph-tools output").value`))
	b.click(`[data-mode="list"]`)
	b.shown(".graph-frame", 0)
	b.click(`[data-mode="graph"]`)
	b.check(`document.querySelector(".graph-tools output").value===window.savedZoom`)
	b.count(".graph-node", 1)
	b.click(`.center [data-action="more"]`)
	b.count(".graph-node", 3)
	b.click(`[data-view="center"]`)
	b.check(`document.querySelector(".graph-tools output").value==="100%"`)
	b.click(`[data-view="fit"]`)
	b.click(`[data-view="out"]`)
	b.do(cd.Evaluate[cd.Void](`window.savedZoom=document.querySelector(".graph-tools output").value`))
	// A drag starting on a resource pans the graph without following the link.
	point, err := cd.Run(b.ctx, cd.Evaluate[[]float64](`(()=>{
	  const node=document.querySelector(".graph-node [data-resource]");
	  node.scrollIntoView({block:"center"});
	  const r=node.getBoundingClientRect();
	  window.sceneTransform=()=>document.querySelector(".graph-scroll > div").style.transform;
	  window.beforeDrag=sceneTransform();
	  return [r.x+r.width/2,r.y+r.height/2]
	})()`))
	b.must(err)
	held := func(p *input.DispatchMouseEventParams) { p.Button = input.MouseButtonLeft; p.Buttons = 1 }
	b.do(cd.MouseEvent(cd.MousePressed, point[0], point[1], held))
	b.do(cd.MouseEvent(cd.MouseMoved, point[0]+18, point[1], held))
	b.do(cd.MouseEvent(cd.MouseReleased, point[0]+18, point[1], func(p *input.DispatchMouseEventParams) { p.Button = input.MouseButtonLeft }))
	b.check(`window.beforeDrag!==sceneTransform()`)
	b.count("[data-back]", 0)
	b.do(cd.Evaluate[cd.Void](`window.panned=sceneTransform()`))
	b.click(".graph-node [data-resource]")
	b.contains(".inspector dl", "base/other")
	b.contains(".graph-node.center", "rootnode")
	b.click(".graph-node [data-resource]")
	b.check(`!document.querySelector(".graph-node.center").textContent.includes("rootnode")`)
	b.click("[data-back]")
	b.contains(".graph-node.center", "rootnode")
	b.click("[data-back]")
	b.contains(".graph-node.center", "leafnode")
	b.check(`document.querySelector(".graph-tools output").value===window.savedZoom`)
	b.count("[data-back]", 0)
	b.check(`window.panned===sceneTransform()`)
	b.click(`[data-mode="list"]`)
	b.contains(".relations section:first-child", "Depends on 2")
	b.contains(".relations section:first-child", "Inferred · ID match")
	b.contains(".relations section:last-child", "Used by 0")
	b.click(".relations [data-resource]")
	b.contains(".relations section:last-child", "leafnode")
	b.click("[data-back]")
	b.contains(".inspector dl", "leafnode")
	b.count(".graph-node", 0)
	b.click(`[data-mode="graph"]`)
	b.count(".graph-node", 3)
	b.count(".shared-refs", 0)
	b.check(`new Set(Array.from(document.querySelectorAll(".graph-node"),n=>n.style.left)).size===3`)
	// A block reference is one link, not one inferred edge per instance.
	b.write(state, `{"version":4,"resources":[
 {"mode":"managed","type":"demo_parent","name":"main","instances":[{"attributes":{"name":"first"}},{"attributes":{"name":"second"}}]},
 {"mode":"managed","type":"demo_child","name":"main","instances":[{"attributes":{"name":"leafnode"},"dependencies":["demo_parent.main"]}]}
 ]}`)
	b.do(cd.Reload())
	b.fill("#find", "leafnode")
	b.click(`tr:has(td[title="leafnode"])`)
	b.shown(".graph-node", 2)
	b.click(".graph-members")
	b.shown(".graph-instances [data-resource]", 2)
	b.click(".graph-instances li:last-child button")
	b.contains(".inspector dl", "second")
	b.click("[data-back]")
	b.contains(".graph-node.center", "leafnode")
	b.click(`[data-mode="list"]`)
	b.contains(".relations section:first-child", "Depends on 1")
	b.contains(".relation .source", "Explicit · State")
	b.contains(".relation summary", "2 instances")
	b.click(".relation summary")
	b.click(".relation [data-resource]")
	b.contains(".relations section:last-child", "Used by 1")
	b.contains(".relations section:last-child", "leafnode")
	b.do(cd.EmulateViewport(390, 844))
	b.check(`document.querySelector(".relations section").getBoundingClientRect().right <= innerWidth`)
	b.check(`document.querySelector(".relations section:last-child").offsetTop > document.querySelector(".relations section").offsetTop`)
}
