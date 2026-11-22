package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	claudeSteerTaken  = setupConflict(proto.SetupMessageClaudeKeysTaken)
	claudePrefixTaken = setupConflict(proto.SetupMessageClaudeKeysPrefix)
	claudeKeysBlock   = `{"context":"` + proto.ClaudeKeysContext + `","bindings":{"` + proto.ClaudeSteerKey + `":"` + proto.ClaudeSteerAction + `"}}`
)

var errInvalidKeys = errors.New(proto.SetupMessageInvalidTarget)

type claudeKeyBlock struct {
	index          int
	item, bindings *jsonSpan
	owned          *jsonSpan
	aliases        []*jsonSpan
}

type claudeKeys struct {
	root, bindings *jsonSpan
	chat           []claudeKeyBlock
	ready, sendNow bool
	withdraw       bool
	conflict       error
}

func normalizeClaudeKey(key string) string {
	key = strings.Join(strings.Fields(strings.ToLower(key)), " ")
	key = strings.ReplaceAll(strings.ReplaceAll(key, " +", "+"), "+ ", "+")
	parts := strings.Fields(key)
	for i, part := range parts {
		modifiers := strings.Split(part, "+")
		for j, mod := range modifiers {
			if mod == "control" {
				modifiers[j] = "ctrl"
			}
		}
		parts[i] = strings.Join(modifiers, "+")
	}
	return strings.Join(parts, " ")
}

func readClaudeKeys(data []byte) (claudeKeys, error) {
	cfg := claudeKeys{sendNow: true, withdraw: true}
	root, err := scanSetupJSON(data)
	if err != nil || !utf8.Valid(data) || root.kind != '{' || !root.unique(false) {
		return cfg, errInvalidKeys
	}
	cfg.root, cfg.bindings = root, root.get("bindings")
	if cfg.bindings == nil {
		return cfg, nil
	}
	if cfg.bindings.kind != '[' {
		return cfg, errInvalidKeys
	}
	for index, item := range cfg.bindings.children {
		context, bindings := item.get("context"), item.get("bindings")
		if item.kind != '{' || !item.unique(false) || context == nil || context.kind != '"' || bindings == nil || bindings.kind != '{' || !bindings.unique(false) {
			return cfg, errInvalidKeys
		}
		isChat := setupJSONEqual(data[context.start:context.end], []byte(`"Chat"`))
		block := claudeKeyBlock{index: index, item: item, bindings: bindings}
		for _, binding := range bindings.children {
			if binding.kind != '"' && binding.kind != 'n' {
				return cfg, errInvalidKeys
			}
			var action string
			_ = json.Unmarshal(data[binding.start:binding.end], &action)
			switch normalizeClaudeKey(binding.key) {
			case proto.ClaudeSteerKey:
				if !isChat {
					cfg.conflict = claudeSteerTaken
					continue
				}
				if binding.key != proto.ClaudeSteerKey {
					block.aliases = append(block.aliases, binding)
				}
				if action != proto.ClaudeSteerAction {
					cfg.conflict = claudeSteerTaken
					continue
				}
				cfg.ready = true
				if binding.key == proto.ClaudeSteerKey {
					block.owned = binding
				}
			case "ctrl+x":
				cfg.sendNow = false
				if cfg.conflict == nil {
					cfg.conflict = claudePrefixTaken
				}
			case proto.ClaudeSendNowKey:
				cfg.sendNow = cfg.sendNow && isChat && action == proto.ClaudeSendNowAction
			case "up", "ctrl+u", "backspace":
				cfg.withdraw = false
			}
		}
		if isChat {
			cfg.chat = append(cfg.chat, block)
		}
	}
	return cfg, nil
}

func setupClaudeKeys(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
	bom := bytes.HasPrefix(old, utf8BOM)
	data := bytes.TrimPrefix(old, utf8BOM)
	cfg, err := readClaudeKeys(data)
	if err != nil {
		return nil, nil, err
	}
	var next []byte
	var changes []proto.SetupChange
	if remove {
		next, changes = removeClaudeKeys(data, cfg)
	} else {
		if cfg.conflict != nil {
			return nil, nil, cfg.conflict
		}
		if cfg.ready {
			return old, nil, nil
		}
		parent, pointer := cfg.root, "/bindings"
		member := setupJSONInsert{key: "bindings", raw: []byte("[" + claudeKeysBlock + "]")}
		if len(cfg.chat) > 0 {
			block := cfg.chat[len(cfg.chat)-1]
			parent, pointer = block.bindings, "/bindings/"+setupIndex(block.index)+"/bindings/"+proto.ClaudeSteerKey
			member = setupJSONInsert{key: proto.ClaudeSteerKey, raw: setupJSONEncode(proto.ClaudeSteerAction)}
		} else if cfg.bindings != nil {
			parent, pointer = cfg.bindings, "/bindings/"+setupIndex(len(cfg.bindings.children))
			member = setupJSONInsert{raw: []byte(claudeKeysBlock)}
		}
		edit := setupJSONAppend(data, parent, []setupJSONInsert{member})
		next = setupEdits(data, []setupEdit{edit})
		changes = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: setupLine(data, setupJSONAppendOffset(parent)), Pointer: pointer, Text: setupJSONText(member.raw)}}
	}
	if _, err := readClaudeKeys(next); err != nil {
		return nil, nil, err
	}
	if bom {
		next = append(bytes.Clone(utf8BOM), next...)
	}
	return next, changes, nil
}

func removeClaudeKeys(data []byte, cfg claudeKeys) ([]byte, []proto.SetupChange) {
	if cfg.bindings == nil {
		return data, nil
	}
	var edits []setupEdit
	var changes []proto.SetupChange
	deleted := map[*jsonSpan]bool{}
	for _, block := range cfg.chat {
		pointer := "/bindings/" + setupIndex(block.index)
		for _, alias := range block.aliases {
			// The containing block locates the preserved key without echoing it.
			change := setupJSONChange(data, alias, pointer, proto.SetupOpKeep)
			change.Reason = proto.SetupKeepModified
			changes = append(changes, change)
		}
		if block.owned == nil {
			continue
		}
		if len(block.item.children) == 2 && len(block.bindings.children) == 1 {
			deleted[block.item] = true
			change := setupJSONChange(data, block.item, pointer, proto.SetupOpDelete)
			change.Text = setupJSONText([]byte(claudeKeysBlock))
			changes = append(changes, change)
			continue
		}
		owned := block.owned
		edits = append(edits, setupJSONDeleteEdits(block.bindings, map[*jsonSpan]bool{owned: true})...)
		change := setupJSONChange(data, owned, pointer+"/bindings/"+proto.ClaudeSteerKey, proto.SetupOpDelete)
		change.Text = string(setupJSONEncode(proto.ClaudeSteerAction))
		changes = append(changes, change)
	}
	edits = append(edits, setupJSONDeleteEdits(cfg.bindings, deleted)...)
	return setupEdits(data, edits), changes
}

func (a claudeAgent) ReadSteerConfig(_ Env, cache *steerConfigCache, name string, _ int) agentSteerState {
	// With no custom file the built-in immediate-send chord is active.
	return cache.read(name, a.Kind(), steerConfigSource{
		missingDefaults: true,
		parse: func(data []byte) agentSteerState {
			state := agentSteerState{Steer: proto.SteerSetup}
			if cfg, err := readClaudeKeys(bytes.TrimPrefix(data, utf8BOM)); err == nil {
				state.SendNow = cfg.sendNow
				state.Withdraw = cfg.withdraw
				if cfg.ready && cfg.conflict == nil {
					state.Steer = proto.SteerReady
				}
			}
			return state
		},
	}).state
}
