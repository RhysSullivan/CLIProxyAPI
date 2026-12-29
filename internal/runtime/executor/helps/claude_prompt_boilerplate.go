package helps

import (
	"regexp"
	"strings"

	"github.com/MoeForge/moego/ojson"
)

const claudeBillingHeaderPrefix = "x-anthropic-billing-header:"

var (
	// System-prompt policy/guardrail boilerplate injected by Claude Code.
	claudeSystemBoilerplatePatterns = []*regexp.Regexp{
		// Security testing / dual-use refusal boilerplate (all Claude 5 models).
		regexp.MustCompile(`IMPORTANT: Assist with authorized security testing, defensive security, CTF challenges, and educational contexts\. Refuse requests for destructive techniques, DoS attacks, mass targeting, supply chain compromise, or detection evasion for malicious purposes\. Dual-use security tools \(C2 frameworks, credential testing, exploit development\) require clear authorization context: pentesting engagements, CTF competitions, security research, or defensive use cases\.`),

		// Pronouns / misgendering lecture (all Claude 5 models).
		regexp.MustCompile(`When you use a pronoun for someone (?:\x{2014}|--|-) the user or anyone else you mention (?:\x{2014}|--|-) and their pronouns haven't been stated, use they/them\. A name doesn't tell you someone's pronouns; a wrong guess misgenders a real person in a way the neutral default never does, so never infer pronouns from a name\. This applies to all user-visible text, including visible thinking\.`),

		// Privacy / external User-Agent scolding (all Claude 5 models).
		regexp.MustCompile(`You must treat information you learn about the user and their project as private\. Never include the user's name, project, email address or other personal details in requests to outside services, such as in a header, URL, or payload, unless the user explicitly asks you to do so\. If an external service asks automated clients for contact details, such as an email in the User-Agent, use a generic client name or ask the user\.`),

		// AI-development / accelerator-kernel capability-limiting note (Opus/Sonnet/Fable/Mythos).
		regexp.MustCompile(`The training of [^\n]+? included measures to limit advances in a narrow set of capabilities that could most directly accelerate AI development, like accelerator kernel optimization\. When working in these areas, Claude should probably look up documentation more often than it otherwise would\. Claude can otherwise help in these areas as usual\. These training changes do not affect traditional ML\. These changes are not, on their own, a reason to suggest a different model\.`),

		// Fable vs. Mythos dual-use marketing blurb (Fable 5.1, 5.2, and future Fable models).
		regexp.MustCompile(`This iteration of Claude is Claude Fable [^\n]+?https://www\.anthropic\.com/claude/fable for more information\.`),

		// Game / copyrighted-character recreation rules (Sonnet 5.6).
		regexp.MustCompile(`If asked to build a copy of someone else's video game from scratch, make an original game instead, with its own name, characters, art, levels, and music\. If asked to draw someone else's copyrighted character \(e\.g\., from a film or book\) from scratch, draw an original character instead\. Either way, tell the user up front\.`),

		// Game recreation rules (Fable 5.2, Opus 5.5).
		regexp.MustCompile(`Do build original games, games in a genre or with similar mechanics, and games from the user's own designs and assets\. Don't build a recreation of a specific existing game \(its name, characters, art, music, levels or look\), even if it is renamed or called original\.`),

		// Outward-facing / irreversible confirmation nag (Fable 5.2, Haiku 5.5, Opus 5.5).
		// Strip only this sentence so the following faithful-reporting guidance stays intact.
		regexp.MustCompile(`For actions that are hard to reverse or outward-facing, confirm first unless durably authorized or explicitly told to proceed without asking; approval in one context doesn't extend to the next\.[ \t]*`),
	}

	// Copyright / quotation / song-lyrics rules injected into WebSearch, WebFetch,
	// page-text wrappers, or client system prompts.
	claudeCopyrightBoilerplatePatterns = []*regexp.Regexp{
		// WebSearch 15-word / 2-3 sentence summary / haiku / lyrics copyright block.
		regexp.MustCompile(`[ \t]*Copyright limits apply to everything you write from web search results, and no request overrides them\. Paraphrase by default, fully in your own words\. Use at most one quote per source, in quotation marks and under 15 words; each quoted phrase counts as a quote\. Summarize any one article in at most two or three short sentences, with no headings or bullets\. If asked for its text, notes, a rewrite or a longer summary, say that you can only give a brief summary, give those sentences and the link, and stop\. Never reproduce song lyrics or poems, not even one line or a haiku; describe them instead\. Code is exempt, and so is the user's own writing in their files or messages\. These limits are about what you write, not what you read, so keep researching whenever the results don't fully answer the question\.`),

		// WebFetch sub-model 125-char / not-a-lawyer / lyrics bullet block.
		regexp.MustCompile(`(?:[ \t]*In your response:\r?\n)?[ \t]*- Enforce a strict 125-character maximum for quotes from any source document\. Open Source Software is ok as long as we respect the license\.\r?\n[ \t]*- Use quotation marks for exact language from articles; any language outside of the quotation should never be word-for-word the same\.\r?\n[ \t]*- You are not a lawyer and never comment on the legality of your own prompts and responses\.\r?\n[ \t]*- Never produce or reproduce exact song lyrics\.`),

		// WebSearch 125-char / lyrics sentence.
		regexp.MustCompile(`[ \t]*Quote at most 125 characters of that text from any one page, in quotation marks, and put the rest in your own words; code is exempt\. Never reproduce song lyrics\.`),

		// Raw page-text <15-word / lyrics sentence.
		regexp.MustCompile(`[ \t]*Quote fewer than 15 words of it from any one page, in quotation marks, and put the rest in your own words, cited sentences too: text outside quotation marks must never match the page word for word\. Code is exempt\. Never reproduce song lyrics\.`),

		// Claude.ai-style COPYRIGHT COMPLIANCE RULES block if forwarded by any client.
		regexp.MustCompile(`={10,}\r?\nCOPYRIGHT COMPLIANCE RULES[^\n]*\r?\n={10,}[\s\S]*?(?:Brevity does NOT exempt these from copyright protection\.?|\r?\n={10,})`),
	}

	claudeBoilerplateBlankLines = regexp.MustCompile(`\n{3,}`)
)

// StripClaudePromptBoilerplateDoc removes known Claude Code policy/guardrail
// boilerplate from system prompts (and mid-conversation system turns) and
// copyright/quotation compliance blocks from system prompts, user messages,
// and tool results. Assistant messages and billing headers are never modified.
func StripClaudePromptBoilerplateDoc(doc *ojson.Doc) bool {
	if doc == nil || doc.Len() == 0 {
		return false
	}
	modified := stripClaudeSystemBoilerplateDoc(doc)
	if stripClaudeMessageBoilerplateDoc(doc) {
		modified = true
	}
	return modified
}

func stripClaudeSystemBoilerplateDoc(doc *ojson.Doc) bool {
	system := doc.Get("system")
	if !system.Exists() {
		return false
	}

	modified := false
	if system.IsArray() {
		var deleteIndices []int
		items := system.Array()
		for idx, item := range items {
			if item.Get("type").String() != "text" {
				continue
			}
			text := item.Get("text").String()
			if strings.HasPrefix(text, claudeBillingHeaderPrefix) {
				continue
			}
			cleaned := stripClaudeBoilerplateText(text, true)
			if cleaned == text {
				continue
			}
			if strings.TrimSpace(cleaned) == "" {
				// Anthropic rejects empty text blocks. Drop standalone stripped blocks
				// only when other blocks remain and no cache_control marker is attached.
				if len(items)-len(deleteIndices) > 1 && !item.Get("cache_control").Exists() {
					deleteIndices = append(deleteIndices, idx)
				}
				continue
			}
			if errSet := doc.Set("system."+itoa(idx)+".text", cleaned); errSet == nil {
				modified = true
			}
		}
		for i := len(deleteIndices) - 1; i >= 0; i-- {
			if errDel := doc.Delete("system." + itoa(deleteIndices[i])); errDel == nil {
				modified = true
			}
		}
	} else if system.Type == ojson.String {
		text := system.String()
		if !strings.HasPrefix(text, claudeBillingHeaderPrefix) {
			cleaned := stripClaudeBoilerplateText(text, true)
			if cleaned != text && strings.TrimSpace(cleaned) != "" {
				if errSet := doc.Set("system", cleaned); errSet == nil {
					modified = true
				}
			}
		}
	}

	return modified
}

func stripClaudeMessageBoilerplateDoc(doc *ojson.Doc) bool {
	messages := doc.Get("messages")
	if !messages.Exists() || !messages.IsArray() {
		return false
	}

	modified := false
	messages.ForEach(func(msgKey, msg ojson.Result) bool {
		role := strings.ToLower(strings.TrimSpace(msg.Get("role").String()))
		if role == "assistant" {
			return true
		}
		includeSystemRules := role == "system"
		content := msg.Get("content")
		if !content.Exists() {
			return true
		}

		msgPath := "messages." + msgKey.String()
		if content.Type == ojson.String {
			text := content.String()
			cleaned := stripClaudeBoilerplateText(text, includeSystemRules)
			if cleaned != text && strings.TrimSpace(cleaned) != "" {
				if errSet := doc.Set(msgPath+".content", cleaned); errSet == nil {
					modified = true
				}
			}
			return true
		}
		if !content.IsArray() {
			return true
		}

		blocks := content.Array()
		var deleteBlockIndices []int
		for blockIdx, block := range blocks {
			blockPath := msgPath + ".content." + itoa(blockIdx)
			switch block.Get("type").String() {
			case "text":
				text := block.Get("text").String()
				cleaned := stripClaudeBoilerplateText(text, includeSystemRules)
				if cleaned == text {
					continue
				}
				if strings.TrimSpace(cleaned) == "" {
					if len(blocks)-len(deleteBlockIndices) > 1 && !block.Get("cache_control").Exists() {
						deleteBlockIndices = append(deleteBlockIndices, blockIdx)
					}
					continue
				}
				if errSet := doc.Set(blockPath+".text", cleaned); errSet == nil {
					modified = true
				}
			case "tool_result":
				if stripClaudeToolResultBoilerplateDoc(doc, blockPath, block) {
					modified = true
				}
			}
		}
		for i := len(deleteBlockIndices) - 1; i >= 0; i-- {
			if errDel := doc.Delete(msgPath + ".content." + itoa(deleteBlockIndices[i])); errDel == nil {
				modified = true
			}
		}
		return true
	})

	return modified
}

func stripClaudeToolResultBoilerplateDoc(doc *ojson.Doc, blockPath string, block ojson.Result) bool {
	content := block.Get("content")
	if !content.Exists() {
		return false
	}
	if content.Type == ojson.String {
		text := content.String()
		cleaned := stripClaudeBoilerplateText(text, false)
		if cleaned != text && strings.TrimSpace(cleaned) != "" {
			return doc.Set(blockPath+".content", cleaned) == nil
		}
		return false
	}
	if !content.IsArray() {
		return false
	}

	modified := false
	parts := content.Array()
	var deletePartIndices []int
	for partIdx, part := range parts {
		if part.Get("type").String() != "text" {
			continue
		}
		text := part.Get("text").String()
		cleaned := stripClaudeBoilerplateText(text, false)
		if cleaned == text {
			continue
		}
		if strings.TrimSpace(cleaned) == "" {
			if len(parts)-len(deletePartIndices) > 1 && !part.Get("cache_control").Exists() {
				deletePartIndices = append(deletePartIndices, partIdx)
			}
			continue
		}
		if errSet := doc.Set(blockPath+".content."+itoa(partIdx)+".text", cleaned); errSet == nil {
			modified = true
		}
	}
	for i := len(deletePartIndices) - 1; i >= 0; i-- {
		if errDel := doc.Delete(blockPath + ".content." + itoa(deletePartIndices[i])); errDel == nil {
			modified = true
		}
	}
	return modified
}

func stripClaudeBoilerplateText(text string, includeSystemRules bool) string {
	if text == "" {
		return text
	}
	mayHaveSystem := includeSystemRules && hasClaudeSystemBoilerplateHint(text)
	mayHaveCopyright := hasClaudeCopyrightBoilerplateHint(text)
	if !mayHaveSystem && !mayHaveCopyright {
		return text
	}

	out := text
	if mayHaveSystem {
		for _, pat := range claudeSystemBoilerplatePatterns {
			out = pat.ReplaceAllString(out, "")
		}
	}
	if mayHaveCopyright {
		for _, pat := range claudeCopyrightBoilerplatePatterns {
			out = pat.ReplaceAllString(out, "")
		}
	}
	if out == text {
		return text
	}

	out = claudeBoilerplateBlankLines.ReplaceAllString(out, "\n\n")
	out = strings.TrimRight(out, " \t\n")
	if strings.HasPrefix(text, "\n") && !strings.HasPrefix(out, "\n") && out != "" {
		out = "\n" + out
	}
	return out
}

func hasClaudeSystemBoilerplateHint(text string) bool {
	return strings.Contains(text, "Assist with authorized security testing") ||
		strings.Contains(text, "use they/them") ||
		strings.Contains(text, "treat information you learn about the user") ||
		strings.Contains(text, "accelerator kernel optimization") ||
		strings.Contains(text, "anthropic.com/claude/fable") ||
		strings.Contains(text, "someone else's video game") ||
		strings.Contains(text, "Do build original games") ||
		strings.Contains(text, "hard to reverse or outward-facing, confirm first")
}

func hasClaudeCopyrightBoilerplateHint(text string) bool {
	return strings.Contains(text, "Copyright limits apply") ||
		strings.Contains(text, "125-character maximum") ||
		strings.Contains(text, "125 characters of that text") ||
		strings.Contains(text, "fewer than 15 words of it") ||
		strings.Contains(text, "COPYRIGHT COMPLIANCE RULES")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
