package twitch

import (
	"MyStreamBot/globals"
	"MyStreamBot/helpers"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	tf "MyStreamBot/services/twitch/fetch"

	"github.com/gorilla/websocket"
)

type EventSubCondition struct {
	UserId              string `json:"user_id"`
	BroadcasterUserId   string `json:"broadcaster_user_id"`
	ModeratorUserId     string `json:"moderator_user_id"`
	ToBroadcasterUserId string `json:"to_broadcaster_user_id"`
}

type EventSubTransport struct {
	Method         string `json:"method"`
	SessionId      string `json:"session_id"`
	ConnectedAt    string `json:"connected_at"`
	DisconnectedAt string `json:"disconnected_at"`
}

type EventSub struct {
	Type      string            `json:"type"`
	Version   float64           `json:"version"`
	Condition EventSubCondition `json:"condition"`
	Transport EventSubTransport `json:"transport"`
}

type SessionWelcome struct {
	Metadata struct {
		MessageType string `json:"message_type"`
	} `json:"metadata"`
	Payload struct {
		Session struct {
			ID               string  `json:"id"`
			Status           string  `json:"status"`
			KeepaliveTimeout int     `json:"keepalive_timeout_seconds"`
			ReconnectURL     *string `json:"reconnect_url"`
		} `json:"session"`
	} `json:"payload"`
}

/*
var subTypes = map[string]map[string]any{
	"automod.message.hold": {"version": 2, "requires": "moderator:manage:automod"},
	//automod.message.update,
	//automod.settings.update,
	//automod.terms.update,
	//channel.update,
	"channel.follow": {"version": 2, "requires": "moderator:read:followers"},
	// channel.ad_break.begin,
	// channel.chat.clear,
	// channel.chat.clear_user_messages,
	//'channel.chat.message',
	//"channel.chat.message_delete": {},
	// channel.chat.notification,
	//channel.chat_settings.update,
	//channel.chat.user_message_hold,
	//channel.chat.user_message_update,
	"channel.shared_chat.begin":  {},
	"channel.shared_chat.update": {},
	"channel.shared_chat.end":    {},
	// channel.subscribe,
	// channel.subscription.end,
	// channel.subscription.gift,
	// channel.subscription.message,
	// channel.cheer,
	"channel.raid":  {},
	"channel.ban":   {"requires": "channel:moderate"},
	"channel.unban": {"requires": "channel:moderate"},
	// channel.unban_request.create,
	// channel.unban_request.resolve,
	//"channel.moderate',
	//{ type: "channel.moderate", version: "2' },
	// channel.moderator.add,
	// channel.moderator.remove,
	// //channel.guest_star_session.begin,
	// //channel.guest_star_session.end,
	// //channel.guest_star_guest.update,
	// //channel.guest_star_settings.update,
	"channel.channel_points_automatic_reward_redemption.add": {"requires": "channel:manage:redemptions"},
	//"channel.channel_points_custom_reward.add":               {},
	//"channel.channel_points_custom_reward.update":            {},
	//"channel.channel_points_custom_reward.remove":            {},
	//"channel.channel_points_custom_reward_redemption.add":    {},
	//"channel.channel_points_custom_reward_redemption.update": {},
	//"channel.poll.begin":                                     {},
	//"channel.poll.progress":                                  {},
	//"channel.poll.end":                                       {},
	//"channel.prediction.begin":                               {},
	//"channel.prediction.progress":                            {},
	//"channel.prediction.lock":                                {},
	//"channel.prediction.end":                                 {},
	// channel.suspicious_user.message,
	// channel.suspicious_user.update,
	//"channel.vip.add":    {},
	//"channel.vip.remove": {},
	// channel.warning.acknowledge,
	// channel.warning.send,
	// channel.charity_campaign.donate,
	// channel.charity_campaign.start,
	// channel.charity_campaign.progress,
	// channel.charity_campaign.stop,
	// conduit.shard.disabled,
	// drop.entitlement.grant,
	// extension.bits_transaction.create,
	// channel.goal.begin,
	// channel.goal.progress,
	// channel.goal.end,
	// channel.hype_train.begin,
	// channel.hype_train.progress,
	// channel.hype_train.end,
	// channel.shield_mode.begin,
	// channel.shield_mode.end,
	// channel.shoutout.create,
	// channel.shoutout.receive,
	"stream.online":  {},
	"stream.offline": {},
	// user.authorization.grant,
	// user.authorization.revoke,
	// user.update,
	// user.whisper.message
}*/

var messageHandlers = map[string]func(map[string]any, map[string]any){
	"session_welcome": func(payload, metadata map[string]any) {
		session, ok := payload["session"].(map[string]any)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] session_welcome: invalid session type")
			return
		}
		sessionId, ok := session["id"].(string)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] session_welcome: invalid session id type")
			return
		}
		globals.GetState().SetTwitchEventSubId(sessionId)
		subscribeToEvents()
		helpers.Printf(helpers.Twitch, "Session: %s", sessionId)
		globals.SafeSend(globals.WsBroadcast, globals.SocketMessage{
			Type: "twitch-eventsub-session-welcome",
			Data: map[string]any{
				"payload":  payload,
				"metadata": metadata,
			},
		}, "WsBroadcast", false)
	},
	"session_keepalive": func(payload, metadata map[string]any) {
		//helpers.Logf(helpers.Twitch, "[TWITCH EventSub] Session Keepalive %v", metadata)
		//ts.execute("session_keepalive", metadata);
		globals.SafeSend(globals.WsBroadcast, globals.SocketMessage{
			Type: "twitch-eventsub-keepalive",
			Data: map[string]any{
				"payload":  payload,
				"metadata": metadata,
			},
		}, "WsBroadcast", false)
	},
	"notification": func(payload, metadata map[string]any) {
		helpers.Printf(helpers.Twitch, "[TWITCH EventSub] notification %v", payload)

		sub, ok := payload["subscription"].(map[string]any)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] notification: invalid subscription type")
			return
		}
		eventType, ok := sub["type"].(string)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] notification: invalid subscription type field")
			return
		}
		globals.EventQueue <- globals.Event{
			Type: "twitch-eventsub-notification",
			Data: map[string]any{
				"payload":  payload,
				"metadata": metadata,
			},
		}

		event, ok := payload["event"].(map[string]any)
		if !ok {
			return
		}
		switch eventType {
		case "stream.online":
			user := globals.GetState().GetTwitchUser()
			if user.StreamDetails == nil {
				var err error
				user.StreamDetails, err = GetStreamData(user.UserID)
				if err != nil {
					helpers.Logf(helpers.ERROR, "[Twitch EventSub] notification: failed to fetch stream data: %v", err)
					return
				}
				globals.GetState().SetTwitchStreamDetails(*user.StreamDetails)
				return
			}

			startedAt, ok := event["started_at"].(string)
			if ok {
				user.StreamDetails.StartedAt = startedAt
			}
			globals.GetState().SetTwitchStreamDetails(*user.StreamDetails)
		case "stream.offline":
			user := globals.GetState().GetTwitchUser()
			if user.StreamDetails == nil {
				return
			}
			user.StreamDetails.StartedAt = ""
			globals.GetState().SetTwitchStreamDetails(*user.StreamDetails)
		case "channel.update":
			user := globals.GetState().GetTwitchUser()
			if user.StreamDetails == nil {
				var err error
				user.StreamDetails, err = GetStreamData(user.UserID)
				if err != nil {
					helpers.Logf(helpers.ERROR, "[Twitch EventSub] notification: failed to fetch stream data: %v", err)
					return
				}
				globals.GetState().SetTwitchStreamDetails(*user.StreamDetails)
				return
			}
			title, _ := event["title"].(string)
			lang, _ := event["language"].(string)
			catId, _ := event["category_id"].(string)
			catName, _ := event["category_name"].(string)
			user.StreamDetails.Title = title
			user.StreamDetails.Language = lang
			user.StreamDetails.GameId = catId
			user.StreamDetails.GameName = catName
			if labels, ok := event["content_classification_labels"].([]string); ok && slices.Contains(labels, "MatureGame") {
				user.StreamDetails.IsMature = false
			}
			globals.GetState().SetTwitchStreamDetails(*user.StreamDetails)
		}
	},
}

var (
	eventSubMu sync.RWMutex
)

func connectToEventSub() {
	u, err := url.Parse(globals.GetConfig().GetEventSubWebSocketURL())
	if err != nil {
		helpers.Logf(helpers.ERROR, "[Twitch] Invalid EventSubWebSocketURL: %v", err)
		return
	}
	conn, resp, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil {
		if resp != nil {
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				helpers.Logf(helpers.ERROR, "[TWITCH] connectToEventSub io.ReadAll failed: %v", err)
			} else {
				helpers.Logf(helpers.ERROR, "[Twitch] Handshake failed (%d): %s", resp.StatusCode, string(body))
			}
		}
		helpers.Logf(helpers.ERROR, "[Twitch] Error connecting: %v", err)
		time.Sleep(10 * time.Second)
		//StartEventSub(clientID, token, broadcasterID)
		return
	}
	eventSubMu.Lock()
	//EventSubConn = conn

	messageHandlers["session_reconnect"] = func(payload, metadata map[string]any) {
		session, ok := payload["session"].(map[string]any)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] session_reconnect: invalid session type")
			return
		}
		reconnectURL, ok := session["reconnect_url"].(string)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] session_reconnect: invalid reconnect_url type")
			return
		}
		helpers.Logf(helpers.WARN, "[Twitch EventSub] Reconnect requested: %s", reconnectURL)
		eventSubMu.Lock()
		defer eventSubMu.Unlock()
		conn.Close()
		//EventSubConn.Close()
		conn, _, err := websocket.DefaultDialer.Dial(reconnectURL, nil)
		if err != nil {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] Error reconnecting: %v", err)
			time.Sleep(5 * time.Second)
			connectToEventSub()
			return
		}

		go listenToEventSub(conn)
		//EventSubConn = conn
	}
	helpers.Printf(helpers.Twitch, "[Twitch EventSub] WebSocket connection opened successfully!")
	eventSubMu.Unlock()

	go listenToEventSub(conn)
}

func listenToEventSub(conn *websocket.Conn) {
	helpers.Log(helpers.INFO, "Started eventsub listener!")
	defer func() {
		if conn != nil {
			conn.Close()
		}
		helpers.Printf(helpers.Twitch, "[Twitch EventSub] Reading ended.")
		if globals.GetState().GetTwitchUser().Token != "" {
			connectToEventSub()
		}
	}()

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] Read error: %v", err)
			break // <- Sai naturalmente do loop
		}

		var base map[string]any
		if err := json.Unmarshal(msg, &base); err != nil {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] Error decoding JSON: %v", err)
			continue
		}

		meta, ok := base["metadata"].(map[string]any)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] Metadata type assertion failed")
			continue
		}

		msgType, ok := meta["message_type"].(string)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] Invalid message_type")
			continue
		}

		handler := messageHandlers[msgType]

		if handler == nil {
			helpers.Logf(helpers.ERROR, "[TWITCH EventSub] Handler not found %s", msgType)
			continue
		}

		payload, ok := base["payload"].(map[string]any)
		if !ok {
			helpers.Logf(helpers.ERROR, "[Twitch EventSub] Invalid payload type")
			continue
		}

		handler(payload, meta)
	}

	helpers.Logf(helpers.INFO, "[TWITCH EventSub] Is not in the loop!")
}

func subscribeToEvents() {
	urlAPIEventSub = globals.GetConfig().GetEventSubAPIURL()

	var data = EventSub{
		Type:    "",
		Version: 1,
		Condition: EventSubCondition{
			UserId:              globals.GetState().GetTwitchUser().UserID,
			BroadcasterUserId:   globals.GetState().GetTwitchUser().UserID,
			ModeratorUserId:     globals.GetState().GetTwitchUser().UserID,
			ToBroadcasterUserId: globals.GetState().GetTwitchUser().UserID,
		},
		Transport: EventSubTransport{
			Method:    "websocket",
			SessionId: globals.GetState().GetTwitchEventSubId(),
		},
	}
	e := globals.GetState().GetData("TwitchSubEventsConnectedEvents")
	events := []string{}
	if e != nil {
		events, _ = e.([]string)
	}

	oldSubs, _ := tf.GetEventSubscriptions()

	if oldSubs != nil && oldSubs.Data != nil {
		for _, sub := range oldSubs.Data {
			if sub.Transport.Method == "websocket" && sub.Condition.BroadcasterUserId == data.Condition.BroadcasterUserId && sub.Transport.SessionID != data.Transport.SessionId {
				tf.DeleteEventSubscriptions(sub.ID)
			}
		}
	}
	subTypes := globals.GetConfig().GetTwitchSubTypes()
	for name, sub := range subTypes {
		data.Type = name
		data.Version = 1
		if sub["version"] != nil {
			if v, ok := sub["version"].(float64); ok {
				data.Version = v
			}
		}
		jsonData, err := json.Marshal(data)
		if err != nil {
			helpers.Logf(helpers.ERROR, "[TWITCH] subscribe json.Marshal failed: %v", err)
			continue
		}
		req, err := http.NewRequest("POST", urlAPIEventSub, bytes.NewBuffer(jsonData))
		if err != nil {
			helpers.Logf(helpers.ERROR, "[TWITCH] subscribe http.NewRequest failed: %v", err)
			continue
		}
		tf.AddAuthHeaders(req)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			helpers.Logf(helpers.ERROR, "[Twitch Sub] err: %v", err)
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != 204 {
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				helpers.Logf(helpers.ERROR, "[TWITCH] sub io.ReadAll failed: %v", err)
				continue
			}
			var d struct {
				Error   string `json:"error"`
				Status  int    `json:"status"`
				Message string `json:"message"`
				Data    []any  `json:"data"`
			}
			if err := json.Unmarshal(body, &d); err != nil {
				helpers.Logf(helpers.ERROR, "[TWITCH] sub json.Unmarshal failed: %v [%v]", err, string(body))
			}

			if d.Status != 0 || len(d.Data) == 0 {
				helpers.Logf(helpers.ERROR, "[TWITCH EventSub] %s: %s", d.Error, d.Message)
				continue
			}

			cd, ok := d.Data[0].(map[string]any)
			if !ok {
				continue
			}
			eventType, ok := cd["type"].(string)
			if ok {
				events = append(events, eventType)
			}

			if cd["max_total_cost"] != nil && cd["total_cost"] != nil {
				maxCost, maxOk := cd["max_total_cost"].(float64)
				cost, costOk := cd["total_cost"].(float64)
				if maxOk && costOk && maxCost < cost {
					helpers.Logf(helpers.ERROR, "Twitch max cost reached!")
				}
			}
		}
		globals.GetState().SetData("TwitchSubEventsConnectedEvents", events)
	}
}
