package main

import (
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/chromedp/chromedp"
)

// selectorType distinguishes how a selector expression should be evaluated.
type selectorType int

const (
	selectorCSS   selectorType = iota
	selectorXPath selectorType = iota
)

// resolvedSelector bundles a selector string with its type.
type resolvedSelector struct {
	raw   string
	stype selectorType
}

// resolveSelector inspects the selector string and decides whether it is an
// XPath expression or a CSS selector, returning the appropriate resolved form.
//
// Rules:
//   - Starts with "/", "./", ".//" or "(" → XPath. No CSS selector can start that way.
//   - Anything else                       → CSS
func resolveSelector(sel string, logger *slog.Logger) resolvedSelector {
	if isXPath(sel) {
		logger.Debug("resolved selector as XPath", slog.String("selector", sel))
		return resolvedSelector{raw: sel, stype: selectorXPath}
	}
	logger.Debug("resolved selector as CSS", slog.String("selector", sel))
	return resolvedSelector{raw: sel, stype: selectorCSS}
}

func isXPath(sel string) bool {
	return strings.HasPrefix(sel, "/") || strings.HasPrefix(sel, "./") || strings.HasPrefix(sel, "(")
}

// click clicks the first matching element.
func (rs resolvedSelector) click() chromedp.Action[chromedp.Void] {
	if rs.stype == selectorXPath {
		return chromedp.Click(chromedp.Search(rs.raw))
	}
	return chromedp.Click(chromedp.CSS(rs.raw))
}

// fill clears the first matching input and types value into it.
func (rs resolvedSelector) fill(value string) chromedp.Action[chromedp.Void] {
	if rs.stype == selectorXPath {
		sel := chromedp.Search(rs.raw)
		return chromedp.Steps(chromedp.Clear(sel), chromedp.SendKeys(sel, value))
	}
	sel := chromedp.CSS(rs.raw)
	return chromedp.Steps(chromedp.Clear(sel), chromedp.SendKeys(sel, value))
}

// focus puts the cursor into the first matching input.
func (rs resolvedSelector) focus() chromedp.Action[chromedp.Void] {
	if rs.stype == selectorXPath {
		return chromedp.Focus(chromedp.Search(rs.raw))
	}
	return chromedp.Focus(chromedp.CSS(rs.raw))
}

// elementStateJS defines the JS helpers rendered(el) and usable(el).
const elementStateJS = `function rendered(el) {
    if (!el) return false;
    var style = window.getComputedStyle(el);
    if (style.display === 'none') return false;
    if (style.visibility === 'hidden') return false;
    var rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  }
  function usable(el) { return rendered(el) && !el.disabled; }`

// jsString embeds a Go string safely into a JavaScript snippet.
func jsString(value string) string {
	// Marshalling a plain string cannot fail; invalid UTF-8 is replaced.
	data, _ := json.Marshal(value)
	return string(data)
}

// elementJS returns a JavaScript expression that evaluates to the first
// matching element, or null when there is none or the selector is invalid.
func (rs resolvedSelector) elementJS() string {
	lookup := `document.querySelector(` + jsString(rs.raw) + `)`
	if rs.stype == selectorXPath {
		lookup = `document.evaluate(` + jsString(rs.raw) + `, document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue`
	}
	return `(function(){ try { return ` + lookup + `; } catch(e) { return null; } })()`
}

// visibilityJS returns a self-contained JavaScript snippet that returns true
// when the element identified by rs.raw is visible and enabled, false
// otherwise.  The snippet is safe against missing elements and JS errors.
func (rs resolvedSelector) visibilityJS() string {
	return `(function(){
  ` + elementStateJS + `
  try { return usable(` + rs.elementJS() + `); } catch(e) { return false; }
})()`
}

// selectOptionJS picks the entry of a <select> whose value or text equals value.
// It returns "selected", "missing" when there is no such entry, or "input" when
// the element is not a <select> and has to be typed into instead.
func (rs resolvedSelector) selectOptionJS(value string) string {
	return `(function(){
  var el = ` + rs.elementJS() + `;
  if (!el || el.tagName !== 'SELECT') return 'input';
  var wanted = ` + jsString(value) + `;
  for (var i = 0; i < el.options.length; i++) {
    if (el.options[i].value === wanted || el.options[i].text.trim() === wanted) {
      el.selectedIndex = i;
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
      return 'selected';
    }
  }
  return 'missing';
})()`
}
