package main

import (
	"fmt"
	"os"

	"github.com/urfave/cli/v2"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func chatAction(provider string) cli.ActionFunc {
	return func(c *cli.Context) error {
		cfg, err := callConfigFromCLI(c)
		if err != nil {
			return err
		}

		d, err := newDemoHub(nil)
		if err != nil {
			return err
		}

		tools := !c.Bool("no-tools")

		defaultPrompt := "Say hello in one short sentence."
		if tools {
			defaultPrompt = "What is the weather in Kyiv right now?"
		}

		in := chatInput{
			Config:       cfg,
			Instructions: c.String("instructions"),
			Prompt:       promptArg(c, defaultPrompt),
			Tools:        tools,
			Stream:       c.Bool("stream"),
		}
		if in.Stream {
			in.OnDelta = func(text string) { fmt.Fprint(os.Stdout, text) }
		}

		res, err := d.runChat(c.Context, provider, in)
		if err != nil {
			return err
		}

		if in.Stream {
			fmt.Fprintf(os.Stdout, "\n# deltas=%d\n", res.Deltas)
			printToolCalls(os.Stdout, res.ToolCalls)
			printTokenUsage(os.Stdout, res.Usage)

			return nil
		}

		printLLM(os.Stdout, res.Text, res.ToolCalls, res.Usage)

		return nil
	}
}

func embedAction(provider string) cli.ActionFunc {
	return func(c *cli.Context) error {
		cfg, err := callConfigFromCLI(c)
		if err != nil {
			return err
		}

		d, err := newDemoHub(nil)
		if err != nil {
			return err
		}

		res, err := d.runEmbed(c.Context, provider, embedInput{
			Config:    cfg,
			Inputs:    textArgs(c, []string{"refund policy"}),
			InputType: c.String("input-type"),
		})
		if err != nil {
			return err
		}

		printEmbedView(os.Stdout, res)

		return nil
	}
}

func cohereRerank(c *cli.Context) error {
	cfg, err := callConfigFromCLI(c)
	if err != nil {
		return err
	}

	d, err := newDemoHub(nil)
	if err != nil {
		return err
	}

	res, err := d.runRerank(c.Context, rerankInput{
		Config:    cfg,
		Query:     c.String("query"),
		Documents: c.StringSlice("doc"),
	})
	if err != nil {
		return err
	}

	printRerank(os.Stdout, aiprovider.RerankResponse{Hits: res.Hits}, res.Usage)

	return nil
}

func cohereTranscribe(c *cli.Context) error {
	cfg, err := callConfigFromCLI(c)
	if err != nil {
		return err
	}

	d, err := newDemoHub(nil)
	if err != nil {
		return err
	}

	path := c.String("file")

	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	audioMIME := c.String("mime")
	if audioMIME == "" {
		audioMIME = bareAudioMIME("", path)
	}

	res, err := d.runTranscribe(c.Context, transcribeInput{
		Config:   cfg,
		Audio:    file,
		MIME:     audioMIME,
		Language: c.String("language"),
	})
	if err != nil {
		return err
	}

	fmt.Fprintln(os.Stdout, res.Text)
	fmt.Fprintf(os.Stdout, "\n# usage prompt=%d response=%d\n", res.Usage.PromptTokens, res.Usage.ResponseTokens)

	return nil
}

func printEmbedView(w *os.File, res embedResult) {
	fmt.Fprintf(w, "vectors=%d\n", len(res.Vectors))

	for _, v := range res.Vectors {
		fmt.Fprintf(w, "  [%d] dim=%d head=%v\n", v.Index, v.Dim, v.Head)
	}

	fmt.Fprintf(w, "\n# usage tokens=%d chunks=%d\n", res.Usage.Tokens, res.Usage.Chunks)
}
