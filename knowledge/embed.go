// Package knowledge embeds the ServiceSphere knowledge base (policies, FAQ,
// handbooks) that the RAG assistant answers from. Each Markdown file starts
// with a front-matter block:
//
//	---
//	title: Cancellation & refund policy
//	visibility: public   # public | customer | provider | admin
//	---
//
// The files are synchronised into knowledge_documents at startup; admins can
// add or edit more documents from the admin console.
package knowledge

import "embed"

//go:embed docs/*.md
var Docs embed.FS
